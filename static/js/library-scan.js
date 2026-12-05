// Physical library — create or complete a piece of furniture from photos.
// Photos are uploaded as a scan job processed in the background (queue); the list of scans
// is polled, so a scan started on the phone can be reviewed from the computer.
(function () {
  var root = document.getElementById("library-scan-root");
  if (!root) return;

  function parseAttr(name, fallback) {
    try {
      return JSON.parse(root.getAttribute(name) || "null") || fallback;
    } catch (e) {
      return fallback;
    }
  }
  var T = parseAttr("data-i18n", {});
  var FURNITURE = parseAttr("data-furniture", []);
  var PRESET = parseAttr("data-preset", {});
  function t(key, vars) {
    var s = T[key] || key;
    if (vars) {
      Object.keys(vars).forEach(function (k) {
        s = s.split("{" + k + "}").join(String(vars[k]));
      });
    }
    return s;
  }

  var MAX_PHOTOS = parseInt(root.getAttribute("data-max-photos"), 10) || 10;
  var MAX_EDGE = 1600;
  var HDR = { "X-Requested-With": "XMLHttpRequest" };

  var el = function (id) {
    return document.getElementById(id);
  };
  var fileInput = el("scan-photos");
  var thumbs = el("scan-thumbs");
  var analyzeBtn = el("scan-analyze");
  var stepUpload = el("scan-step-upload");
  var stepReview = el("scan-step-review");
  var errorBox = el("scan-error");
  var flashEl = el("scan-flash");
  var jobsBox = el("scan-jobs");
  var jobList = el("scan-joblist");
  var uploadTarget = el("scan-upload-target");
  var summaryEl = el("scan-summary");
  var notesEl = el("scan-notes");
  var listEl = el("scan-list");
  var createBtn = el("scan-create");
  var restartBtn = el("scan-restart");
  var stage = el("scan-stage");
  var nameInput = el("scan-name");
  var roomInput = el("scan-room");
  var furnSelect = el("scan-furniture");
  var rowSelect = el("scan-row");
  var caseInput = el("scan-case");
  var destHint = el("scan-dest-hint");
  var destNextBtn = el("scan-dest-next");
  var uploadDestWrap = el("scan-upload-dest-wrap");
  var uploadDest = el("scan-upload-dest");

  var photos = [];
  var job = null; // job under review
  var result = null;
  var scene3d = null;
  var activeCase = null;
  var filterCheck = false; // review: show only the spines that were not identified
  var editing = null; // "r-c-b" of the spine being identified by hand
  var photoCount = 0; // photos of the scan under review still on the server
  var lbIndex = 0;
  var photoStrip = el("scan-photostrip");
  var lightbox = el("scan-lightbox");
  var lbImg = el("scan-lightbox-img");
  var lbBody = el("scan-lightbox-body");
  var lbTitle = el("scan-lightbox-title");
  var lbCaption = el("scan-lightbox-caption");
  var pollTimer = null;
  var uploadPreset = PRESET && PRESET.furniture_id ? PRESET : null;

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function showError(msg) {
    errorBox.textContent = msg || "";
    errorBox.hidden = !msg;
    if (msg) errorBox.scrollIntoView({ behavior: "smooth", block: "nearest" });
  }

  function flash(msg) {
    flashEl.textContent = msg || "";
    flashEl.hidden = !msg;
  }

  function show(step) {
    stepUpload.hidden = step !== "upload";
    stepReview.hidden = step !== "review";
    jobsBox.classList.toggle("is-compact", step === "review");
  }

  function furnitureById(id) {
    for (var i = 0; i < FURNITURE.length; i++) if (FURNITURE[i].id === id) return FURNITURE[i];
    return null;
  }

  // Spot right after what is already shelved in the bookcase: last cubby used on the last
  // shelf holding volumes, else the next shelf, else a new shelf below. Lets a big bookcase be
  // filled in several scans without working out the position each time.
  function nextSpot(f) {
    var sh = (f && f.shelves) || [];
    var last = -1;
    sh.forEach(function (s, i) {
      if (s.used_cases > 0) last = i;
    });
    if (last < 0) return { row: sh.length ? sh[0].label : "", case: 1 };
    var s = sh[last];
    if (s.used_cases < s.case_count) return { row: s.label, case: s.used_cases + 1 };
    if (last + 1 < sh.length) return { row: sh[last + 1].label, case: 1 };
    return { row: "", case: 1 };
  }

  function targetLabel(tg) {
    var f = furnitureById(tg.furniture_id);
    if (!f) return "";
    if (tg.auto) {
      var n = nextSpot(f);
      return t("target_line_next", { f: f.name, r: n.row || t("dest_new_row_short"), c: n.case });
    }
    return t("target_line", { f: f.name, r: tg.row || t("dest_new_row_short"), c: tg.case || 1 });
  }

  /* ---------- scans list ---------- */

  function stateLabel(j) {
    switch (j.state) {
      case "queued":
        return j.queue_position > 1 ? t("state_queued_n", { n: j.queue_position - 1 }) : t("state_queued");
      case "reading":
        return t("state_reading");
      case "resolving":
        if (j.waiting && j.message) {
          var m = j.message.split(":");
          return t("state_waiting", { api: m[1] || "API", s: m[2] || "60" });
        }
        return t("state_resolving", { d: j.progress_done, n: Math.max(0, j.progress_total - 1) });
      case "identifying":
        return t("state_identifying");
      case "ready":
        if (!j.stats) return t("state_ready");
        return (
          t("state_ready_stats", { m: j.stats.matched, a: j.stats.to_add, u: j.stats.unknown }) +
          (j.stats.ai_error ? " · " + t("ai_error_short", { d: j.stats.ai_error }) : "")
        );
      case "applied":
        return t("state_applied");
      case "failed":
        return t("state_failed", { d: j.error || "" });
    }
    return j.state;
  }

  function isActive(j) {
    return j.state === "queued" || j.state === "reading" || j.state === "resolving" || j.state === "identifying";
  }

  function fmtDate(s) {
    var d = new Date(String(s).replace(" ", "T").replace(/\+00$/, "Z") + (/[Z+]/.test(String(s).slice(10)) ? "" : "Z"));
    if (isNaN(d)) return s;
    return d.toLocaleString(undefined, { day: "2-digit", month: "short", hour: "2-digit", minute: "2-digit" });
  }

  function renderJobs(jobs) {
    jobsBox.hidden = !jobs.length;
    var html = "";
    jobs.forEach(function (j) {
      var pct = 0;
      if (j.state === "reading") pct = 15;
      if (j.state === "resolving" && j.progress_total) pct = 20 + Math.round((70 * j.progress_done) / j.progress_total);
      if (j.state === "identifying") pct = 92;
      var actions = "";
      if (j.state === "ready") actions += '<button type="button" class="btn btn-primary" data-review="' + esc(j.id) + '">' + esc(t("review")) + "</button>";
      if (j.state === "applied" && j.furniture_url) {
        actions += '<a class="btn btn-secondary" href="' + esc(j.furniture_url) + '">' + esc(t("open_furniture")) + "</a>";
        if (furnitureById(j.furniture_id))
          actions += '<button type="button" class="btn btn-secondary" data-continue="' + esc(j.furniture_id) + '">' + esc(t("continue_short")) + "</button>";
      }
      if (j.state === "failed") actions += '<button type="button" class="btn btn-secondary" data-retry="' + esc(j.id) + '">' + esc(t("retry")) + "</button>";
      if (j.state === "ready")
        actions += '<button type="button" class="library-scan-job-x" data-retry="' + esc(j.id) + '" aria-label="' + esc(t("retry_lookup")) + '" title="' + esc(t("retry_lookup")) + '">↻</button>';
      if (!isActive(j) || j.state === "queued")
        actions += '<button type="button" class="library-scan-job-x" data-dismiss="' + esc(j.id) + '" aria-label="' + esc(t("dismiss")) + '" title="' + esc(t("dismiss")) + '">✕</button>';
      html +=
        '<li class="library-scan-job is-' + esc(j.state) + (job && job.id === j.id ? " is-current" : "") + '">' +
        '<div class="library-scan-job-main"><strong>' + esc(t("job_title", { n: j.photo_count, d: fmtDate(j.created_at) })) + "</strong>" +
        (j.target && j.state !== "applied" ? '<small>' + esc(targetLabel(j.target)) + "</small>" : "") +
        '<span class="library-scan-job-state">' + (isActive(j) ? '<span class="library-scan-spinner is-small" aria-hidden="true"></span>' : "") + esc(stateLabel(j)) + "</span>" +
        (isActive(j) ? '<span class="library-scan-bar"><span style="width:' + pct + '%"></span></span>' : "") +
        "</div><div class=\"library-scan-job-actions\">" + actions + "</div></li>";
    });
    jobList.innerHTML = html;
  }

  jobList.addEventListener("click", function (ev) {
    var b = ev.target.closest("button");
    if (!b) return;
    if (b.hasAttribute("data-review")) openJob(b.getAttribute("data-review"));
    if (b.hasAttribute("data-retry")) jobAction(b.getAttribute("data-retry"), "retry");
    if (b.hasAttribute("data-dismiss")) jobAction(b.getAttribute("data-dismiss"), "dismiss");
    if (b.hasAttribute("data-continue")) {
      if (job) closeReview();
      uploadPreset = { furniture_id: +b.getAttribute("data-continue"), auto: true };
      renderUploadTarget();
      stepUpload.scrollIntoView({ behavior: "smooth", block: "start" });
    }
  });

  function jobAction(id, action) {
    fetch("/api/library/scan/jobs/" + encodeURIComponent(id) + "/" + action, { method: "POST", headers: HDR })
      .then(function () {
        if (job && job.id === id) closeReview();
        refreshJobs();
      });
  }

  function refreshJobs() {
    clearTimeout(pollTimer);
    return fetch("/api/library/scan/jobs", { headers: HDR })
      .then(function (r) {
        return r.json();
      })
      .then(function (data) {
        var jobs = (data && data.jobs) || [];
        renderJobs(jobs);
        var active = jobs.some(isActive);
        pollTimer = setTimeout(refreshJobs, active ? 3000 : 20000);
        return jobs;
      })
      .catch(function () {
        pollTimer = setTimeout(refreshJobs, 10000);
        return [];
      });
  }

  /* ---------- step 1: photos ---------- */

  function renderThumbs() {
    var html = "";
    photos.forEach(function (p, i) {
      html +=
        "<li>" +
        (p.url ? '<img src="' + esc(p.url) + '" alt="">' : "") +
        '<span class="library-scan-thumb-n">' +
        (i + 1) +
        '</span><button type="button" data-remove="' +
        i +
        '" aria-label="' +
        esc(t("remove_photo")) +
        '">✕</button></li>';
    });
    thumbs.innerHTML = html;
    thumbs.querySelectorAll("[data-remove]").forEach(function (b) {
      b.addEventListener("click", function () {
        photos.splice(parseInt(b.getAttribute("data-remove"), 10), 1);
        renderThumbs();
      });
    });
    analyzeBtn.disabled = photos.length === 0;
  }

  // Destination chosen before taking the photos: a new bookcase, or the rest of an existing one.
  function renderUploadTarget() {
    if (uploadPreset && !furnitureById(uploadPreset.furniture_id)) uploadPreset = null;
    uploadDestWrap.hidden = !FURNITURE.length;
    uploadDest.innerHTML =
      '<option value="">' + esc(t("upload_dest_new")) + "</option>" +
      FURNITURE.map(function (f) {
        return '<option value="' + f.id + '">' + esc(t("upload_dest_existing", { f: f.name })) + "</option>";
      }).join("");
    uploadDest.value = uploadPreset ? String(uploadPreset.furniture_id) : "";
    if (!uploadPreset) {
      uploadTarget.hidden = true;
      return;
    }
    uploadTarget.hidden = false;
    uploadTarget.innerHTML = "<span>" + esc(t("upload_target", { t: targetLabel(uploadPreset) })) + "</span>";
  }

  uploadDest.addEventListener("change", function () {
    var id = +uploadDest.value;
    uploadPreset = id ? { furniture_id: id, auto: true } : null;
    renderUploadTarget();
  });

  fileInput.addEventListener("change", function () {
    Array.prototype.slice.call(fileInput.files || []).forEach(function (f) {
      if (photos.length >= MAX_PHOTOS || !/^image\//.test(f.type)) return;
      var entry = { file: f, url: "" };
      photos.push(entry);
      thumbnail(f).then(function (url) {
        entry.url = url;
        renderThumbs();
      });
    });
    fileInput.value = "";
    renderThumbs();
  });

  // Small data: URL preview (the CSP does not allow blob: images).
  function thumbnail(file) {
    return new Promise(function (resolve) {
      var reader = new FileReader();
      reader.onload = function () {
        var img = new Image();
        img.onload = function () {
          var s = Math.min(1, 320 / Math.max(img.naturalWidth, img.naturalHeight));
          var c = document.createElement("canvas");
          c.width = Math.max(1, Math.round(img.naturalWidth * s));
          c.height = Math.max(1, Math.round(img.naturalHeight * s));
          c.getContext("2d").drawImage(img, 0, 0, c.width, c.height);
          resolve(c.toDataURL("image/jpeg", 0.8));
        };
        img.onerror = function () {
          resolve("");
        };
        img.src = reader.result;
      };
      reader.onerror = function () {
        resolve("");
      };
      reader.readAsDataURL(file);
    });
  }

  // Resize to MAX_EDGE and re-encode as JPEG (also converts HEIC where the browser can decode it).
  function downscale(file) {
    function draw(src, w, h) {
      var scale = Math.min(1, MAX_EDGE / Math.max(w, h));
      var cw = Math.round(w * scale);
      var ch = Math.round(h * scale);
      var c = document.createElement("canvas");
      c.width = cw;
      c.height = ch;
      c.getContext("2d").drawImage(src, 0, 0, cw, ch);
      return new Promise(function (resolve) {
        c.toBlob(
          function (b) {
            resolve(b || file);
          },
          "image/jpeg",
          0.86
        );
      });
    }
    if (window.createImageBitmap) {
      return createImageBitmap(file, { imageOrientation: "from-image" })
        .then(function (bmp) {
          return draw(bmp, bmp.width, bmp.height);
        })
        .catch(function () {
          return file;
        });
    }
    return new Promise(function (resolve) {
      var img = new Image();
      img.onload = function () {
        draw(img, img.naturalWidth, img.naturalHeight).then(resolve);
      };
      img.onerror = function () {
        resolve(file);
      };
      var reader = new FileReader();
      reader.onload = function () {
        img.src = reader.result;
      };
      reader.onerror = function () {
        resolve(file);
      };
      reader.readAsDataURL(file);
    });
  }

  function errorMessage(data) {
    var code = data && data.error;
    if (code === "too_large") return t("err_too_large");
    if (code === "bad_format" || code === "bad_photo") return t("err_bad_format");
    if (code === "name") return t("err_name");
    if (code === "too_many") return t("err_too_many");
    if (code === "furniture") return t("err_furniture");
    return t("err_generic");
  }

  analyzeBtn.addEventListener("click", function () {
    if (!photos.length) return;
    showError("");
    analyzeBtn.disabled = true;
    analyzeBtn.textContent = t("sending");
    Promise.all(photos.map(function (p) { return downscale(p.file); }))
      .then(function (blobs) {
        var fd = new FormData();
        blobs.forEach(function (b, i) {
          fd.append("photos", b, "photo-" + (i + 1) + ".jpg");
        });
        if (uploadPreset) {
          fd.append("furniture_id", uploadPreset.furniture_id);
          fd.append("row", uploadPreset.row || "");
          fd.append("case", uploadPreset.case || "");
          if (uploadPreset.auto) fd.append("auto", "1");
        }
        return fetch("/api/library/scan", { method: "POST", headers: HDR, body: fd });
      })
      .then(function (r) {
        return r.json().catch(function () { return { ok: false }; }).then(function (data) {
          if (!r.ok || !data || !data.ok) throw data || {};
          return data.job;
        });
      })
      .then(function () {
        photos = [];
        renderThumbs();
        flash(t("sent"));
        refreshJobs();
      })
      .catch(function (data) {
        showError(errorMessage(data));
      })
      .then(function () {
        analyzeBtn.textContent = t("analyze");
        analyzeBtn.disabled = photos.length === 0;
      });
  });

  /* ---------- step 2: review ---------- */

  function defaultInclude(b) {
    if (b.status === "matched" && b.match) return !b.match.placed_at;
    if (b.status === "add" && b.add) return !((b.add.origin === "ai" || b.add.origin === "read") && b.confidence === "low");
    return false;
  }

  function selectable(b) {
    return (b.status === "matched" && !!b.match) || (b.status === "add" && !!b.add);
  }

  function prepare(res) {
    res.rows = res.rows || [];
    res.rows.forEach(function (row) {
      row.cases = row.cases && row.cases.length ? row.cases : [{ books: [] }];
      row.cases.forEach(function (cs) {
        cs.books = cs.books || [];
        cs.books.forEach(function (b) {
          b.include = defaultInclude(b);
        });
      });
    });
    return res;
  }

  function openJob(id) {
    showError("");
    fetch("/api/library/scan/jobs/" + encodeURIComponent(id), { headers: HDR })
      .then(function (r) { return r.json(); })
      .then(function (data) {
        if (!data || !data.ok || !data.job || data.job.state !== "ready" || !data.job.result) throw data;
        job = data.job;
        filterCheck = false;
        editing = null;
        photoCount = +data.photos || 0;
        if (Array.isArray(data.furniture)) FURNITURE = data.furniture;
        result = prepare(job.result);
        activeCase = null;
        initDestination(job.target);
        show("review");
        renderReview();
        renderPhotos();
        refreshJobs();
        stepReview.scrollIntoView({ behavior: "smooth", block: "start" });
      })
      .catch(function () {
        showError(t("err_generic"));
      });
  }

  function closeReview() {
    closePhoto();
    photoCount = 0;
    job = null;
    result = null;
    show("upload");
    refreshJobs();
  }

  function counts() {
    var c = { place: 0, add: 0 };
    result.rows.forEach(function (row) {
      if (row.removed) return;
      row.cases.forEach(function (cs) {
        if (cs.removed) return;
        cs.books.forEach(function (b) {
          if (!b.include || !selectable(b)) return;
          if (b.status === "add") c.add++;
          else c.place++;
        });
      });
    });
    return c;
  }

  function bookTitle(b) {
    if (b.match) return { title: b.match.title, volume: b.match.volume, kind: b.match.kind };
    if (b.add) return { title: b.add.title, volume: b.add.volume, kind: b.add.kind };
    return null;
  }

  function destination() {
    var v = (stepReview.querySelector('input[name="scan-dest"]:checked') || {}).value;
    if (v === "existing" && furnSelect.value) {
      return { furniture_id: +furnSelect.value, row: rowSelect.value, case: Math.max(1, parseInt(caseInput.value, 10) || 1) };
    }
    return null;
  }

  // Shelves / cubbies removed in the review (badly framed photo, already on another photo)
  // are left out: the following ones move up / left, as they will be saved.
  function rowKept(row) {
    return !row.removed && row.cases.some(function (cs) { return !cs.removed; });
  }

  function caseSlot(row, ci) {
    var n = 0;
    for (var i = 0; i < ci; i++) if (!row.cases[i].removed) n++;
    return n;
  }

  function caseFromSlot(row, slot) {
    for (var i = 0, n = 0; i < row.cases.length; i++) {
      if (row.cases[i].removed) continue;
      if (n === slot) return i;
      n++;
    }
    return -1;
  }

  function sceneData() {
    var shelves = [];
    var placements = [];
    var pid = 1;
    var dest = destination();
    var rowOffset = 0;
    var caseOffset = dest ? dest.case - 1 : 0;
    var baseLabels = [];
    if (dest) {
      var f = furnitureById(dest.furniture_id);
      baseLabels = f ? f.shelves.map(function (s) { return s.label; }) : [];
      var idx = baseLabels.indexOf(dest.row);
      rowOffset = idx >= 0 ? idx : baseLabels.length;
    }
    var anyRemoved = result.rows.some(function (r) { return !rowKept(r); });
    var vi = -1; // index among the shelves kept (a removed shelf leaves no gap)
    result.rows.forEach(function (row, ri) {
      if (!rowKept(row)) return;
      vi++;
      var maxBooks = 8;
      var kept = 0;
      row.cases.forEach(function (cs) {
        if (cs.removed) return;
        kept++;
        maxBooks = Math.max(maxBooks, cs.books.length);
      });
      var label = dest ? baseLabels[rowOffset + vi] || String.fromCharCode(65 + Math.min(25, rowOffset + vi)) : anyRemoved ? String.fromCharCode(65 + Math.min(25, vi)) : row.label;
      shelves.push({ id: ri + 1, label: label, case_count: caseOffset + kept, books_per_case: Math.min(120, maxBooks), sort_order: vi });
      row.cases.forEach(function (cs, ci) {
        if (cs.removed) return;
        var pos = 0;
        var cn = caseOffset + caseSlot(row, ci) + 1;
        cs.books.forEach(function (b) {
          if (!b.include || !selectable(b)) return;
          var bt = bookTitle(b);
          pos++;
          placements.push({
            id: pid++, shelf_id: ri + 1, case_num: cn, position: pos,
            media_kind: bt.kind, title: bt.title, volume: bt.volume, code: label + cn + "-" + pos,
          });
        });
      });
    });
    return { shelves: shelves, placements: placements };
  }

  function updateScene() {
    if (!scene3d) return;
    var d = sceneData();
    scene3d.update(d.shelves, d.placements, activeCase);
  }

  // Spines that end up neither placed nor added: unknown, number unreadable, duplicate.
  function needsCheck(b) {
    return !selectable(b);
  }

  function countCheck() {
    var n = 0;
    result.rows.forEach(function (row) {
      if (row.removed) return;
      row.cases.forEach(function (cs) {
        if (cs.removed) return;
        cs.books.forEach(function (b) {
          if (needsCheck(b)) n++;
        });
      });
    });
    return n;
  }

  function statusLabel(b) {
    if (b.status === "unknown" && !b.read_title && !b.spine_text) return t("status_unknown_blank");
    if (b.status === "matched" && b.match && b.match.placed_at) return t("placed_at", { p: b.match.placed_at });
    if (b.status === "add" && b.add) return t("status_add_" + (b.add.origin || "collection"));
    return t("status_" + b.status);
  }

  function renderReview() {
    var s = result.stats || {};
    summaryEl.textContent = t("summary2", { read: s.read || 0, matched: s.matched || 0, add: s.to_add || 0, unknown: s.unknown || 0 });
    var notes = (result.warnings || []).map(function (w) {
      return t("warn_" + w, { d: (result.stats && result.stats.ai_error) || "" });
    });
    if (result.notes) notes.push(result.notes);
    notesEl.textContent = notes.join(" ");
    notesEl.hidden = !notes.length;
    var html = "";
    var nCheck = countCheck();
    if (!nCheck) filterCheck = false;
    if (nCheck) {
      html +=
        '<div class="library-scan-filter" role="group">' +
        '<button type="button" data-filter="all" class="' + (filterCheck ? "" : "is-active") + '">' + esc(t("filter_all", { n: s.read || 0 })) + "</button>" +
        '<button type="button" data-filter="check" class="' + (filterCheck ? "is-active" : "") + '">' + esc(t("filter_check", { n: nCheck })) + "</button></div>";
    }
    result.rows.forEach(function (row, ri) {
      var rowCheck = 0;
      row.cases.forEach(function (cs) {
        if (cs.removed) return;
        cs.books.forEach(function (b) {
          if (needsCheck(b)) rowCheck++;
        });
      });
      var ph = photoForRow(ri);
      if (row.removed) {
        if (filterCheck) return;
        html +=
          '<section class="library-scan-row is-removed"><h3>' + esc(t("shelf", { l: row.label })) + "</h3>" +
          '<p class="library-scan-removed">' + esc(t("row_removed", { n: row.cases.reduce(function (n, cs) { return n + cs.books.length; }, 0) })) +
          ' <button type="button" class="btn btn-secondary btn-sm" data-row-restore="' + ri + '">' + esc(t("row_restore")) + "</button></p></section>";
        return;
      }
      if (filterCheck && !rowCheck) return;
      html +=
        '<section class="library-scan-row"><h3>' + esc(t("shelf", { l: row.label })) +
        (ph >= 0 ? ' <button type="button" class="library-scan-photo-link" data-photo="' + ph + '">' + esc(t("photo_n", { n: ph + 1 })) + "</button>" : "") +
        ' <button type="button" class="library-scan-photo-link is-danger" data-row-remove="' + ri + '" title="' + esc(t("row_remove_hint")) + '">' +
        esc(t("row_remove")) + "</button></h3>";
      row.cases.forEach(function (cs, ci) {
        if (cs.removed) {
          if (filterCheck) return;
          html +=
            '<div class="library-scan-case is-removed"><div class="library-scan-case-head"><span class="library-code">' + esc(row.label + (ci + 1)) + "</span></div>" +
            '<p class="library-scan-removed">' + esc(t("case_removed", { n: cs.books.length })) +
            ' <button type="button" class="btn btn-secondary btn-sm" data-case-restore="' + ri + "-" + ci + '">' + esc(t("row_restore")) + "</button></p></div>";
          return;
        }
        if (filterCheck && !cs.books.some(needsCheck)) return;
        html +=
          '<div class="library-scan-case" id="scan-case-' + ri + "-" + ci + '"><div class="library-scan-case-head" data-case="' + ri + "-" + ci + '" title="' + esc(t("show_in_3d")) + '"><span class="library-code">' +
          esc(row.label + (ci + 1)) + "</span><span>" +
          (cs.books.length ? esc(t("books_count", { n: cs.books.length })) : esc(t("empty_case"))) + "</span>" +
          '<button type="button" class="library-scan-photo-link is-danger library-scan-case-remove" data-case-remove="' + ri + "-" + ci + '" title="' + esc(t("row_remove_hint")) + '">' +
          esc(t("case_remove")) + "</button></div>";
        if (cs.books.length) html += "<ul>";
        cs.books.forEach(function (b, bi) {
          if (filterCheck && !needsCheck(b)) return;
          var id = "scan-b-" + ri + "-" + ci + "-" + bi;
          var key = ri + "-" + ci + "-" + bi;
          var ok = selectable(b);
          var bt = bookTitle(b);
          var main = bt
            ? bt.title + " · T" + bt.volume
            : b.read_title || b.spine_text
            ? (b.read_title || b.spine_text) + (b.read_volume ? " · " + b.read_volume : "")
            : t("unreadable");
          var sub = esc(statusLabel(b));
          var read = b.spine_text || b.read_title;
          if (bt && read && read.toLowerCase() !== String(bt.title).toLowerCase()) {
            sub += " · " + esc(t("read_as", { t: read + (b.read_volume ? " " + b.read_volume : "") }));
          }
          if (b.add && b.add.authors) sub += " · " + esc(b.add.authors);
          if (b.confidence === "low") sub += " · <em>" + esc(t("confidence_low")) + "</em>";
          var thumb = "";
          var img = (b.match && b.match.image_path) || (b.add && b.add.image_url) || "";
          if (img && /^(https?:)?\//.test(img)) thumb = '<img class="library-scan-cover" src="' + esc(img) + '" alt="" loading="lazy">';
          html +=
            '<li class="library-scan-book is-' + esc(b.status) + (ok ? "" : " is-off") +
            (b.match && b.match.placed_at ? " is-placed" : "") +
            (b.add && (b.add.origin === "ai" || b.add.origin === "read") ? " is-ai" : "") +
            '"><label for="' + id + '"><input type="checkbox" id="' + id + '" data-r="' + ri + '" data-c="' + ci + '" data-b="' + bi + '"' +
            (b.include ? " checked" : "") + (ok ? "" : " disabled") + ">" + thumb +
            '<span class="library-scan-book-text"><strong>' + esc(main) + "</strong><small>" + sub + "</small>" +
            (needsCheck(b) || b.manual
              ? '<small class="library-scan-pos">' + esc(t("position", { r: row.label, c: ci + 1, n: bi + 1, t: cs.books.length })) + "</small>"
              : "") +
            "</span></label>" +
            (needsCheck(b) || b.manual ? manualForm(b, key) : "") +
            (needsCheck(b) && photoCount
              ? '<button type="button" class="btn btn-secondary btn-sm library-scan-identify" data-photo="' + Math.max(0, ph) + '" data-caption="' +
                esc(t("position", { r: row.label, c: ci + 1, n: bi + 1, t: cs.books.length })) + '">' + esc(t("see_photo")) + "</button>"
              : "") +
            "</li>";
        });
        if (cs.books.length) html += "</ul>";
        html += "</div>";
      });
      html += "</section>";
    });
    listEl.innerHTML = html;
    listEl.querySelectorAll("[data-filter]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        filterCheck = btn.getAttribute("data-filter") === "check";
        renderReview();
        listEl.scrollTop = 0;
      });
    });
    listEl.querySelectorAll("[data-case-remove], [data-case-restore]").forEach(function (btn) {
      btn.addEventListener("click", function (ev) {
        ev.stopPropagation();
        var remove = btn.hasAttribute("data-case-remove");
        var p = btn.getAttribute(remove ? "data-case-remove" : "data-case-restore").split("-");
        result.rows[+p[0]].cases[+p[1]].removed = remove;
        activeCase = null;
        renderReview();
        updateDestHint();
        updateScene();
      });
    });
    listEl.querySelectorAll("[data-row-remove], [data-row-restore]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var remove = btn.hasAttribute("data-row-remove");
        var ri = +btn.getAttribute(remove ? "data-row-remove" : "data-row-restore");
        result.rows[ri].removed = remove;
        activeCase = null;
        renderReview();
        updateDestHint();
        updateScene();
      });
    });
    listEl.querySelectorAll("[data-photo]").forEach(function (btn) {
      btn.addEventListener("click", function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        openPhoto(+btn.getAttribute("data-photo"), btn.getAttribute("data-caption") || "");
      });
    });
    listEl.querySelectorAll("[data-case]").forEach(function (head) {
      head.addEventListener("click", function () {
        var p = head.getAttribute("data-case").split("-");
        var dest = destination();
        activeCase = { shelfId: +p[0] + 1, caseNum: caseSlot(result.rows[+p[0]], +p[1]) + 1 + (dest ? dest.case - 1 : 0) };
        if (scene3d) scene3d.setActive(activeCase);
        listEl.querySelectorAll(".library-scan-case.is-active").forEach(function (n) { n.classList.remove("is-active"); });
        head.parentNode.classList.add("is-active");
      });
    });
    listEl.querySelectorAll("[data-identify]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        editing = btn.getAttribute("data-identify");
        renderReview();
        var f = listEl.querySelector('[data-manual="' + editing + '"] input[name=title]');
        if (f) f.focus();
      });
    });
    listEl.querySelectorAll("[data-manual]").forEach(function (form) {
      form.addEventListener("submit", function (ev) {
        ev.preventDefault();
        var p = form.getAttribute("data-manual").split("-");
        var b = result.rows[+p[0]].cases[+p[1]].books[+p[2]];
        var title = (form.elements.title.value || "").trim();
        var vol = parseInt(form.elements.volume.value, 10);
        if (!title || !(vol >= 1)) {
          (title ? form.elements.volume : form.elements.title).focus();
          return;
        }
        var kind = form.elements.kind.value === "bd" ? "bd" : "manga";
        var wasCheck = needsCheck(b);
        b.status = "add";
        b.manual = true;
        b.match = null;
        b.add = { kind: kind, title: title, volume: vol, type: kind === "bd" ? "BD" : "Manga", source: "manual", origin: "manual" };
        b.include = true;
        if (wasCheck && result.stats) {
          result.stats.to_add = (result.stats.to_add || 0) + 1;
          result.stats.unknown = Math.max(0, (result.stats.unknown || 0) - 1);
        }
        editing = null;
        renderReview();
      });
      form.querySelector("[data-cancel]").addEventListener("click", function () {
        editing = null;
        renderReview();
      });
    });
    listEl.querySelectorAll("input[type=checkbox]").forEach(function (cb) {
      cb.addEventListener("change", function () {
        result.rows[+cb.getAttribute("data-r")].cases[+cb.getAttribute("data-c")].books[+cb.getAttribute("data-b")].include = cb.checked;
        updateCreateLabel();
        updateScene();
      });
    });
    updateCreateLabel();
    ensureScene();
  }

  /* ---------- photos of the scan (compare with what was recognised) ---------- */

  function photoURL(i) {
    return "/api/library/scan/jobs/" + encodeURIComponent(job.id) + "/photos/" + i;
  }

  // One photo per shelf is the advice given: when the counts match, shelf i is photo i.
  function photoForRow(ri) {
    return photoCount && result && photoCount === result.rows.length ? ri : -1;
  }

  function renderPhotos() {
    photoStrip.hidden = !photoCount;
    if (!photoCount) {
      photoStrip.innerHTML = "";
      return;
    }
    var html = '<span class="library-scan-photostrip-title">' + esc(t("photos_title")) + "</span><ul>";
    for (var i = 0; i < photoCount; i++) {
      html += '<li><button type="button" data-strip="' + i + '" aria-label="' + esc(t("photo_n", { n: i + 1 })) + '"><img src="' + esc(photoURL(i)) +
        '" alt="" loading="lazy"><span>' + (i + 1) + "</span></button></li>";
    }
    photoStrip.innerHTML = html + "</ul>";
    photoStrip.querySelectorAll("[data-strip]").forEach(function (b) {
      b.addEventListener("click", function () {
        openPhoto(+b.getAttribute("data-strip"), "");
      });
    });
  }

  function openPhoto(i, caption) {
    if (!photoCount || !job) return;
    lbIndex = (i + photoCount) % photoCount;
    lbImg.src = photoURL(lbIndex);
    lbTitle.textContent = t("photo_n", { n: lbIndex + 1 }) + " / " + photoCount;
    if (caption !== undefined) {
      lbCaption.textContent = caption || "";
      lbCaption.hidden = !caption;
    }
    lbBody.classList.remove("is-zoomed");
    lightbox.hidden = false;
    document.body.classList.add("library-scan-lightbox-open");
  }

  function closePhoto() {
    lightbox.hidden = true;
    lbImg.removeAttribute("src");
    document.body.classList.remove("library-scan-lightbox-open");
  }

  if (lightbox) {
    lightbox.addEventListener("click", function (ev) {
      var b = ev.target.closest("[data-lb]");
      if (b) {
        var a = b.getAttribute("data-lb");
        if (a === "close") closePhoto();
        if (a === "prev") openPhoto(lbIndex - 1);
        if (a === "next") openPhoto(lbIndex + 1);
        return;
      }
      if (ev.target === lbImg) lbBody.classList.toggle("is-zoomed"); // tap: real size / fit
      else if (ev.target === lightbox || ev.target === lbBody) closePhoto();
    });
    document.addEventListener("keydown", function (ev) {
      if (lightbox.hidden) return;
      if (ev.key === "Escape") closePhoto();
      if (ev.key === "ArrowLeft") openPhoto(lbIndex - 1);
      if (ev.key === "ArrowRight") openPhoto(lbIndex + 1);
    });
  }

  // Identify a spine by hand: series / title, volume number, manga or BD. It is then added
  // to the collection and placed like the others.
  function manualForm(b, key) {
    if (editing !== key) {
      return '<button type="button" class="btn btn-secondary btn-sm library-scan-identify" data-identify="' + key + '">' +
        esc(t(b.manual ? "identify_edit" : "identify")) + "</button>";
    }
    var title = (b.add && b.add.title) || b.series || b.read_title || b.spine_text || "";
    var vol = (b.add && b.add.volume) || b.read_volume || "";
    var kind = (b.add && b.add.kind) || (b.kind === "bd" ? "bd" : "manga");
    return (
      '<form class="library-scan-manual" data-manual="' + key + '">' +
      '<input name="title" maxlength="200" autocomplete="off" placeholder="' + esc(t("identify_title")) + '" value="' + esc(title) + '">' +
      '<input name="volume" type="number" min="1" max="999" inputmode="numeric" placeholder="' + esc(t("identify_volume")) + '" value="' + esc(vol) + '">' +
      '<select name="kind"><option value="manga"' + (kind === "manga" ? " selected" : "") + ">" + esc(t("identify_manga")) + "</option>" +
      '<option value="bd"' + (kind === "bd" ? " selected" : "") + ">" + esc(t("identify_bd")) + "</option></select>" +
      '<div class="library-scan-manual-actions"><button type="button" class="btn btn-secondary btn-sm" data-cancel>' + esc(t("identify_cancel")) + "</button>" +
      '<button type="submit" class="btn btn-primary btn-sm">' + esc(t("identify_ok")) + "</button></div></form>"
    );
  }

  function updateCreateLabel() {
    var c = counts();
    var dest = destination();
    var key = dest ? "add_to_n" : "create_n2";
    createBtn.textContent = t(key, { n: c.place + c.add, a: c.add });
  }

  /* ---------- destination ---------- */

  function fillRows() {
    var f = furnitureById(+furnSelect.value);
    var html = "";
    (f ? f.shelves : []).forEach(function (s) {
      html += '<option value="' + esc(s.label) + '">' + esc(t("shelf", { l: s.label })) + " · " + esc(t("cases_n", { n: s.case_count })) + "</option>";
    });
    html += '<option value="">' + esc(t("dest_new_row")) + "</option>";
    rowSelect.innerHTML = html;
  }

  function updateDestHint() {
    var dest = destination();
    if (!dest || !result) {
      destHint.textContent = "";
      return;
    }
    var rows = result.rows.filter(rowKept).length;
    var cases = 0;
    result.rows.forEach(function (r) {
      if (rowKept(r)) cases = Math.max(cases, r.cases.filter(function (cs) { return !cs.removed; }).length);
    });
    var n = nextSpot(furnitureById(dest.furniture_id));
    var atNext = n.row === dest.row && n.case === dest.case;
    destHint.textContent =
      t("dest_hint", { r: rows, c: cases, s: dest.row || t("dest_new_row_short"), k: dest.case }) +
      (atNext ? " " + t("dest_is_next") : "");
    destNextBtn.hidden = atNext;
  }

  function setDestPosition(pos) {
    rowSelect.value = pos.row || "";
    if (rowSelect.value !== (pos.row || "")) rowSelect.value = "";
    caseInput.value = pos.case || 1;
  }

  function syncDest() {
    var v = (stepReview.querySelector('input[name="scan-dest"]:checked') || {}).value;
    stepReview.querySelectorAll("[data-dest]").forEach(function (n) {
      n.hidden = n.getAttribute("data-dest") !== v;
    });
    updateDestHint();
    if (result) {
      updateCreateLabel();
      updateScene();
    }
  }

  function initDestination(target) {
    el("scan-dest-existing-opt").hidden = !FURNITURE.length;
    furnSelect.innerHTML = FURNITURE.map(function (f) {
      return '<option value="' + f.id + '">' + esc(f.name) + "</option>";
    }).join("");
    var tg = target && furnitureById(target.furniture_id) ? target : null;
    if (tg) {
      furnSelect.value = String(tg.furniture_id);
      fillRows();
      setDestPosition(tg.auto ? nextSpot(furnitureById(tg.furniture_id)) : tg);
    } else {
      fillRows();
      setDestPosition(nextSpot(furnitureById(+furnSelect.value)));
    }
    stepReview.querySelector('input[name="scan-dest"][value="' + (tg ? "existing" : "new") + '"]').checked = true;
    syncDest();
  }

  stepReview.querySelectorAll('input[name="scan-dest"]').forEach(function (r) {
    r.addEventListener("change", syncDest);
  });
  furnSelect.addEventListener("change", function () {
    fillRows();
    setDestPosition(nextSpot(furnitureById(+furnSelect.value)));
    syncDest();
  });
  destNextBtn.addEventListener("click", function () {
    setDestPosition(nextSpot(furnitureById(+furnSelect.value)));
    syncDest();
  });
  rowSelect.addEventListener("change", syncDest);
  caseInput.addEventListener("input", syncDest);

  function ensureScene() {
    if (scene3d) {
      updateScene();
      return;
    }
    import("/static/js/library-scene.js?v=3")
      .then(function (mod) {
        scene3d = mod.createLibraryScene(stage, {
          interactive: true,
          onPick: function (shelfId, caseNum) {
            activeCase = { shelfId: shelfId, caseNum: caseNum };
            scene3d.setActive(activeCase);
            var dest = destination();
            var ci = caseFromSlot(result.rows[shelfId - 1], caseNum - 1 - (dest ? dest.case - 1 : 0));
            var target = el("scan-case-" + (shelfId - 1) + "-" + ci);
            if (target) {
              listEl.querySelectorAll(".library-scan-case.is-active").forEach(function (n) { n.classList.remove("is-active"); });
              target.classList.add("is-active");
              target.scrollIntoView({ behavior: "smooth", block: "nearest" });
            }
          },
        });
        updateScene();
      })
      .catch(function () {
        stage.innerHTML = "";
        stage.hidden = true;
      });
  }

  var zIn = el("scan-zoom-in");
  var zOut = el("scan-zoom-out");
  var zReset = el("scan-view-reset");
  if (zIn) zIn.addEventListener("click", function () { if (scene3d) scene3d.zoomIn(); });
  if (zOut) zOut.addEventListener("click", function () { if (scene3d) scene3d.zoomOut(); });
  if (zReset) zReset.addEventListener("click", function () { if (scene3d) scene3d.resetView(); });

  restartBtn.addEventListener("click", closeReview);

  createBtn.addEventListener("click", function () {
    var dest = destination();
    var name = (nameInput.value || "").trim();
    if (!dest && !name) {
      showError(t("err_name"));
      nameInput.focus();
      return;
    }
    if (!result.rows.some(rowKept)) {
      showError(t("err_all_removed"));
      return;
    }
    var payload = {
      job_id: job.id,
      name: name,
      room: (roomInput.value || "").trim(),
      target: dest,
      rows: result.rows.filter(rowKept).map(function (row) {
        return {
          cases: row.cases.filter(function (cs) { return !cs.removed; }).map(function (cs) {
            return {
              items: cs.books
                .filter(function (b) { return b.include && selectable(b); })
                .map(function (b) {
                  if (b.status === "add") return { add: b.add };
                  return { kind: b.match.kind, work_id: b.match.work_id, move: !!b.match.placed_at };
                }),
            };
          }),
        };
      }),
    };
    createBtn.disabled = true;
    fetch("/api/library/scan/apply", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Requested-With": "XMLHttpRequest" },
      body: JSON.stringify(payload),
    })
      .then(function (r) {
        return r.json().then(function (data) {
          if (!r.ok || !data.ok) throw data;
          window.location.href = data.url;
        });
      })
      .catch(function (data) {
        createBtn.disabled = false;
        showError(errorMessage(data));
      });
  });

  show("upload");
  renderUploadTarget();
  refreshJobs().then(function () {
    if (PRESET && PRESET.job) openJob(PRESET.job);
  });
})();
