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

  var MAX_PHOTOS = parseInt(root.getAttribute("data-max-photos"), 10) || 6;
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
        if (Array.isArray(data.furniture)) FURNITURE = data.furniture;
        result = prepare(job.result);
        activeCase = null;
        initDestination(job.target);
        show("review");
        renderReview();
        refreshJobs();
        stepReview.scrollIntoView({ behavior: "smooth", block: "start" });
      })
      .catch(function () {
        showError(t("err_generic"));
      });
  }

  function closeReview() {
    job = null;
    result = null;
    show("upload");
    refreshJobs();
  }

  function counts() {
    var c = { place: 0, add: 0 };
    result.rows.forEach(function (row) {
      row.cases.forEach(function (cs) {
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
    result.rows.forEach(function (row, ri) {
      var maxBooks = 8;
      row.cases.forEach(function (cs) { maxBooks = Math.max(maxBooks, cs.books.length); });
      var label = dest ? baseLabels[rowOffset + ri] || String.fromCharCode(65 + Math.min(25, rowOffset + ri)) : row.label;
      shelves.push({ id: ri + 1, label: label, case_count: caseOffset + row.cases.length, books_per_case: Math.min(120, maxBooks), sort_order: ri });
      row.cases.forEach(function (cs, ci) {
        var pos = 0;
        cs.books.forEach(function (b) {
          if (!b.include || !selectable(b)) return;
          var bt = bookTitle(b);
          pos++;
          placements.push({
            id: pid++, shelf_id: ri + 1, case_num: caseOffset + ci + 1, position: pos,
            media_kind: bt.kind, title: bt.title, volume: bt.volume, code: label + (caseOffset + ci + 1) + "-" + pos,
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

  function statusLabel(b) {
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
    result.rows.forEach(function (row, ri) {
      html += '<section class="library-scan-row"><h3>' + esc(t("shelf", { l: row.label })) + "</h3>";
      row.cases.forEach(function (cs, ci) {
        html +=
          '<div class="library-scan-case" id="scan-case-' + ri + "-" + ci + '"><div class="library-scan-case-head"><span class="library-code">' +
          esc(row.label + (ci + 1)) + "</span><span>" +
          (cs.books.length ? esc(t("books_count", { n: cs.books.length })) : esc(t("empty_case"))) + "</span></div>";
        if (cs.books.length) html += "<ul>";
        cs.books.forEach(function (b, bi) {
          var id = "scan-b-" + ri + "-" + ci + "-" + bi;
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
            '<span class="library-scan-book-text"><strong>' + esc(main) + "</strong><small>" + sub + "</small></span></label></li>";
        });
        if (cs.books.length) html += "</ul>";
        html += "</div>";
      });
      html += "</section>";
    });
    listEl.innerHTML = html;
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
    var rows = result.rows.length;
    var cases = 0;
    result.rows.forEach(function (r) { cases = Math.max(cases, r.cases.length); });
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
    import("/static/js/library-scene.js?v=1")
      .then(function (mod) {
        scene3d = mod.createLibraryScene(stage, {
          interactive: true,
          onPick: function (shelfId, caseNum) {
            activeCase = { shelfId: shelfId, caseNum: caseNum };
            scene3d.setActive(activeCase);
            var dest = destination();
            var ci = caseNum - 1 - (dest ? dest.case - 1 : 0);
            var target = el("scan-case-" + (shelfId - 1) + "-" + ci);
            if (target) {
              listEl.querySelectorAll(".is-active").forEach(function (n) { n.classList.remove("is-active"); });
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
    var payload = {
      job_id: job.id,
      name: name,
      room: (roomInput.value || "").trim(),
      target: dest,
      rows: result.rows.map(function (row) {
        return {
          cases: row.cases.map(function (cs) {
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
