package server

// Photo scan, steps 3 and 4: series not in the collection are looked up in the catalogue
// APIs (AniList then MangaDex for manga, Open Library for BD), one request per distinct
// series, paced and paused on rate limits. What no API knows (artbooks, rare editions)
// goes to the vision model in one text-only request, as a last resort.

import (
	"context"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"bookstorage/internal/catalog"
	"bookstorage/internal/vision"
)

// Overridable in tests.
var (
	scanSearchAnilist     = catalog.SearchAnilist
	scanSearchMangaDex    = catalog.SearchMangaDex
	scanSearchOpenLibrary = catalog.SearchOpenLibraryBD
	scanRateLimitWait     = 60 * time.Second
	scanRateLimitTries    = 4
)

type scanLookup struct {
	found      bool
	title      string
	source     string
	externalID string
	imageURL   string
	adult      bool
	origin     string
}

// Lookups are cached across scans: the same series often appears on several photos.
var scanLookupCache = struct {
	sync.Mutex
	m map[string]scanLookupCached
}{m: map[string]scanLookupCached{}}

type scanLookupCached struct {
	at time.Time
	v  scanLookup
}

const scanLookupTTL = 24 * time.Hour

func scanCacheGet(key string) (scanLookup, bool) {
	scanLookupCache.Lock()
	defer scanLookupCache.Unlock()
	c, ok := scanLookupCache.m[key]
	if !ok || time.Since(c.at) > scanLookupTTL {
		return scanLookup{}, false
	}
	return c.v, true
}

func scanCachePut(key string, v scanLookup) {
	scanLookupCache.Lock()
	defer scanLookupCache.Unlock()
	if len(scanLookupCache.m) > 5000 {
		scanLookupCache.m = map[string]scanLookupCached{}
	}
	scanLookupCache.m[key] = scanLookupCached{at: time.Now(), v: v}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// bestTitleSim scores catalogue titles against what was read on the spine.
func bestTitleSim(queries []string, titles ...string) float64 {
	best := 0.0
	for _, q := range queries {
		if q == "" {
			continue
		}
		for _, t := range titles {
			if s := titleSimilarity(q, normalizeScanTitle(t)); s > best {
				best = s
			}
		}
	}
	return best
}

// scanCatalogLookup finds one series. rateLimited is called while waiting on an API limit.
func (a *App) scanCatalogLookup(ctx context.Context, media, title, spine string, rateLimited func(api string, wait time.Duration)) scanLookup {
	queries := []string{normalizeScanTitle(title)}
	if s := normalizeScanTitle(spine); s != "" && s != queries[0] {
		queries = append(queries, s)
	}
	key := media + "|" + queries[0]
	if v, ok := scanCacheGet(key); ok {
		return v
	}
	retry := func(api string, isLimit func(error) bool, call func() error) error {
		var err error
		for try := 0; try < scanRateLimitTries; try++ {
			if err = call(); err == nil || !isLimit(err) {
				return err
			}
			wait := scanRateLimitWait * time.Duration(try+1)
			if rateLimited != nil {
				rateLimited(api, wait)
			}
			if !sleepCtx(ctx, wait) {
				return ctx.Err()
			}
		}
		return err
	}
	var out scanLookup
	searchTerms := []string{title}
	if spine != "" && !strings.EqualFold(spine, title) {
		searchTerms = append(searchTerms, spine)
	}

	if media == libraryMediaManga {
		for _, q := range searchTerms {
			var hits []catalog.AnilistResult
			err := retry("anilist", catalog.IsAnilistRateLimit, func() (e error) { hits, e = scanSearchAnilist(q, 5); return })
			if err != nil {
				log.Printf("[library-scan] anilist %q: %v", q, err)
			}
			for _, h := range hits {
				if bestTitleSim(queries, h.Title, h.TitleRomaji, h.TitleEnglish) >= scanSeriesMinSim {
					out = scanLookup{found: true, title: h.Title, source: "anilist", externalID: strconv.Itoa(h.ID), imageURL: h.ImageURL, adult: h.IsAdult, origin: scanOriginAnilist}
					break
				}
			}
			if out.found || ctx.Err() != nil {
				break
			}
			mdHits, err := scanSearchMangaDex(q, 5)
			if err != nil {
				log.Printf("[library-scan] mangadex %q: %v", q, err)
			}
			for _, h := range mdHits {
				if bestTitleSim(queries, h.Title) >= scanSeriesMinSim {
					out = scanLookup{found: true, title: h.Title, source: h.Source, externalID: h.ExternalID, imageURL: h.ImageURL, adult: h.IsAdult, origin: scanOriginMangaDex}
					break
				}
			}
			if out.found {
				break
			}
		}
	} else if media == libraryMediaBD {
		for _, q := range searchTerms {
			var hits []catalog.OpenLibraryBdResult
			err := retry("openlibrary", catalog.IsOpenLibraryRateLimit, func() (e error) { hits, e = scanSearchOpenLibrary(q, 5); return })
			if err != nil {
				log.Printf("[library-scan] openlibrary %q: %v", q, err)
			}
			for _, h := range hits {
				if bestTitleSim(queries, h.Title) >= scanSeriesMinSim {
					// Open Library entries are albums, not series: keep the cover only, not the id.
					out = scanLookup{found: true, title: h.Title, imageURL: h.ImageURL, adult: h.IsAdult, origin: scanOriginOpenLibrary}
					break
				}
			}
			if out.found {
				break
			}
		}
	}
	if ctx.Err() == nil {
		scanCachePut(key, out)
	}
	return out
}

type scanBookRef struct{ r, c, b int }

// resolveScanUnknowns completes res in place: catalogue lookups, then the AI fallback.
func (a *App) resolveScanUnknowns(ctx context.Context, jobID string, res *scanResult, an vision.Analyzer) {
	book := func(ref scanBookRef) *scanBookOut { return &res.Rows[ref.r].Cases[ref.c].Books[ref.b] }
	newSeen := map[string]bool{}
	type group struct {
		media, title, spine string
		refs                []scanBookRef
	}
	var groups []*group
	byKey := map[string]*group{}
	var leftovers []scanBookRef // no collection for the kind ("other"): straight to the AI
	for ri := range res.Rows {
		for ci := range res.Rows[ri].Cases {
			for bi := range res.Rows[ri].Cases[ci].Books {
				b := &res.Rows[ri].Cases[ci].Books[bi]
				if b.Add != nil {
					newSeen[scanNewKey(b.Add)] = true
				}
				if b.Status != scanStatusUnknown || (strings.TrimSpace(b.ReadTitle) == "" && strings.TrimSpace(b.SpineText) == "") {
					continue
				}
				ref := scanBookRef{ri, ci, bi}
				media := scanKindToMedia(b.Kind)
				if media == "" {
					leftovers = append(leftovers, ref)
					continue
				}
				key := media + "|" + normalizeScanTitle(b.ReadTitle)
				g := byKey[key]
				if g == nil {
					g = &group{media: media, title: b.ReadTitle, spine: b.SpineText}
					byKey[key] = g
					groups = append(groups, g)
				}
				g.refs = append(g.refs, ref)
			}
		}
	}

	propose := func(ref scanBookRef, nw *scanNewWork) {
		b := book(ref)
		if nw.Volume <= 0 {
			if scanSingleVolume(b.Format) {
				nw.Volume = 1
			} else {
				b.Status, b.Series = scanStatusVolumeUnknown, nw.Title
				return
			}
		}
		b.Series = nw.Title
		if newSeen[scanNewKey(nw)] {
			b.Status = scanStatusDuplicate
			return
		}
		newSeen[scanNewKey(nw)] = true
		b.Status, b.Add = scanStatusAdd, nw
		if nw.Origin == scanOriginAI {
			res.Stats.AIFound++
		} else {
			res.Stats.APIFound++
		}
	}

	total := len(groups) + 1 // +1: the AI step
	if jobID != "" {
		a.setScanJobState(jobID, scanStateResolving)
		a.setScanJobProgress(jobID, 0, total)
	}
	var unresolved []scanBookRef
	for gi, g := range groups {
		if ctx.Err() != nil {
			return
		}
		lk := a.scanCatalogLookup(ctx, g.media, g.title, g.spine, func(api string, wait time.Duration) {
			if jobID != "" {
				a.setScanJobWaiting(jobID, true, "rate:"+api+":"+strconv.Itoa(int(wait.Seconds())))
			}
		})
		if jobID != "" {
			a.setScanJobWaiting(jobID, false, "")
			a.setScanJobProgress(jobID, gi+1, total)
		}
		if !lk.found {
			unresolved = append(unresolved, g.refs...)
			continue
		}
		for _, ref := range g.refs {
			b := book(ref)
			// Keep the title read / identified on the spine when it matches the catalogue
			// (French edition naming), otherwise the catalogue title.
			title := b.ReadTitle
			if titleSimilarity(normalizeScanTitle(title), normalizeScanTitle(lk.title)) < scanSeriesMinSim {
				title = lk.title
			}
			nw := &scanNewWork{
				Kind: g.media, Title: title, Volume: b.ReadVolume, Type: scanTypeFor(g.media, b.Format),
				Source: lk.source, ExternalID: lk.externalID, IsAdult: lk.adult, Origin: lk.origin,
			}
			if g.media == libraryMediaManga || scanSingleVolume(b.Format) {
				nw.ImageURL = lk.imageURL
			}
			propose(ref, nw)
		}
	}

	// Last resort: the model identifies, from its own knowledge, what no API found.
	unresolved = append(unresolved, leftovers...)
	if len(unresolved) > 0 && an != nil && ctx.Err() == nil {
		if jobID != "" {
			a.setScanJobState(jobID, scanStateIdentifying)
			a.setScanJobProgress(jobID, len(groups), total)
		}
		items := make([]vision.Unresolved, 0, len(unresolved))
		for _, ref := range unresolved {
			b := book(ref)
			items = append(items, vision.Unresolved{SpineText: b.SpineText, Title: b.ReadTitle, Volume: b.ReadVolume, Kind: b.Kind, Format: b.Format})
			if len(items) >= vision.MaxUnresolved {
				break
			}
		}
		ids, err := an.Identify(ctx, items)
		if err != nil {
			log.Printf("[library-scan] job=%s identify: %v", jobID, err)
		}
		for _, id := range ids {
			if !id.Found || id.Index < 0 || id.Index >= len(items) {
				continue
			}
			ref := unresolved[id.Index]
			b := book(ref)
			media := scanKindToMedia(id.Kind)
			if media == "" {
				continue
			}
			b.Kind, b.Format = id.Kind, id.Format
			propose(ref, &scanNewWork{
				Kind: media, Title: id.Title, Volume: b.ReadVolume, Type: scanTypeFor(media, id.Format),
				Authors: id.Authors, Origin: scanOriginAI,
			})
		}
	}
	if jobID != "" {
		a.setScanJobProgress(jobID, total, total)
	}
}
