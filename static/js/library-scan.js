// Physical library — create a piece of furniture from photos.
// Step 1: pick photos (downscaled in the browser), step 2: analysis, step 3: review + create.
(function () {
  var root = document.getElementById("library-scan-root");
  if (!root) return;

  var T = {};
  try {
    T = JSON.parse(root.getAttribute("data-i18n") || "{}") || {};
  } catch (e) {
    T = {};
  }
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

  var el = function (id) {
    return document.getElementById(id);
  };
  var nameInput = el("scan-name");
  var roomInput = el("scan-room");
  var fileInput = el("scan-photos");
  var thumbs = el("scan-thumbs");
  var analyzeBtn = el("scan-analyze");
  var stepUpload = el("scan-step-upload");
  var stepLoading = el("scan-step-loading");
  var stepReview = el("scan-step-review");
  var errorBox = el("scan-error");
  var summaryEl = el("scan-summary");
  var notesEl = el("scan-notes");
  var listEl = el("scan-list");
  var createBtn = el("scan-create");
  var restartBtn = el("scan-restart");
  var stage = el("scan-stage");

  var photos = []; // {file, url}
  var result = null; // server proposal
  var scene3d = null;
  var activeCase = null;

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function showError(msg) {
    if (!errorBox) return;
    errorBox.textContent = msg || "";
    errorBox.hidden = !msg;
    if (msg) errorBox.scrollIntoView({ behavior: "smooth", block: "nearest" });
  }

  function show(step) {
    stepUpload.hidden = step !== "upload";
    stepLoading.hidden = step !== "loading";
    stepReview.hidden = step !== "review";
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
        var i = parseInt(b.getAttribute("data-remove"), 10);
        photos.splice(i, 1);
        renderThumbs();
      });
    });
    analyzeBtn.disabled = photos.length === 0;
  }

  fileInput.addEventListener("change", function () {
    var files = Array.prototype.slice.call(fileInput.files || []);
    files.forEach(function (f) {
      if (photos.length >= MAX_PHOTOS) return;
      if (!/^image\//.test(f.type)) return;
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
    if (code === "analysis") return t("err_analysis", { d: (data && data.detail) || "" });
    return t("err_generic");
  }

  analyzeBtn.addEventListener("click", function () {
    if (!photos.length) return;
    showError("");
    show("loading");
    Promise.all(
      photos.map(function (p) {
        return downscale(p.file);
      })
    )
      .then(function (blobs) {
        var fd = new FormData();
        blobs.forEach(function (b, i) {
          fd.append("photos", b, "photo-" + (i + 1) + ".jpg");
        });
        return fetch("/api/library/scan", {
          method: "POST",
          headers: { "X-Requested-With": "XMLHttpRequest" },
          body: fd,
        });
      })
      .then(function (r) {
        return r
          .json()
          .catch(function () {
            return { ok: false };
          })
          .then(function (data) {
            if (!r.ok || !data || !data.ok) throw data || {};
            return data.result;
          });
      })
      .then(function (res) {
        result = prepare(res);
        show("review");
        renderReview();
      })
      .catch(function (data) {
        show("upload");
        showError(errorMessage(data));
      });
  });

  /* ---------- step 3: review ---------- */

  function prepare(res) {
    res.rows = res.rows || [];
    res.rows.forEach(function (row) {
      row.cases = row.cases && row.cases.length ? row.cases : [{ books: [] }];
      row.cases.forEach(function (cs) {
        cs.books = cs.books || [];
        cs.books.forEach(function (b) {
          b.include = !!(b.match && b.status === "matched" && !b.match.placed_at);
        });
      });
    });
    return res;
  }

  function includedCount() {
    var n = 0;
    result.rows.forEach(function (row) {
      row.cases.forEach(function (cs) {
        cs.books.forEach(function (b) {
          if (b.include && b.match) n++;
        });
      });
    });
    return n;
  }

  function sceneData() {
    var shelves = [];
    var placements = [];
    var pid = 1;
    result.rows.forEach(function (row, ri) {
      var maxBooks = 8;
      row.cases.forEach(function (cs) {
        maxBooks = Math.max(maxBooks, cs.books.length);
      });
      shelves.push({
        id: ri + 1,
        label: row.label,
        case_count: row.cases.length,
        books_per_case: Math.min(120, maxBooks),
        sort_order: ri,
      });
      row.cases.forEach(function (cs, ci) {
        var pos = 0;
        cs.books.forEach(function (b) {
          if (!b.include || !b.match) return;
          pos++;
          placements.push({
            id: pid++,
            shelf_id: ri + 1,
            case_num: ci + 1,
            position: pos,
            media_kind: b.match.kind,
            title: b.match.title,
            volume: b.match.volume,
            code: row.label + (ci + 1) + "-" + pos,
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
    if (b.status === "matched" && b.match && b.match.placed_at) {
      return t("placed_at", { p: b.match.placed_at });
    }
    return t("status_" + b.status);
  }

  function renderReview() {
    summaryEl.textContent = t("summary", { read: result.stats.read, matched: result.stats.matched });
    if (result.notes) {
      notesEl.textContent = result.notes;
      notesEl.hidden = false;
    } else {
      notesEl.hidden = true;
    }
    var html = "";
    result.rows.forEach(function (row, ri) {
      html += '<section class="library-scan-row"><h3>' + esc(t("shelf", { l: row.label })) + "</h3>";
      row.cases.forEach(function (cs, ci) {
        var code = row.label + (ci + 1);
        html +=
          '<div class="library-scan-case" id="scan-case-' +
          ri +
          "-" +
          ci +
          '"><div class="library-scan-case-head"><span class="library-code">' +
          esc(code) +
          "</span><span>" +
          (cs.books.length ? esc(t("books_count", { n: cs.books.length })) : esc(t("empty_case"))) +
          "</span></div>";
        if (cs.books.length) html += "<ul>";
        cs.books.forEach(function (b, bi) {
          var id = "scan-b-" + ri + "-" + ci + "-" + bi;
          var ok = !!b.match;
          var main = ok
            ? b.match.title + " · T" + b.match.volume
            : b.read_title
            ? b.read_title + (b.read_volume ? " · " + b.read_volume : "")
            : t("unreadable");
          var sub = esc(statusLabel(b));
          if (ok && b.read_title && b.read_title.toLowerCase() !== String(b.match.title).toLowerCase()) {
            sub += " · " + esc(t("read_as", { t: b.read_title + (b.read_volume ? " " + b.read_volume : "") }));
          }
          if (b.confidence === "low") sub += ' · <em>' + esc(t("confidence_low")) + "</em>";
          html +=
            '<li class="library-scan-book is-' +
            esc(b.status) +
            (ok ? "" : " is-off") +
            (ok && b.match.placed_at ? " is-placed" : "") +
            '"><label for="' +
            id +
            '"><input type="checkbox" id="' +
            id +
            '" data-r="' +
            ri +
            '" data-c="' +
            ci +
            '" data-b="' +
            bi +
            '"' +
            (b.include ? " checked" : "") +
            (ok ? "" : " disabled") +
            '><span class="library-scan-book-text"><strong>' +
            esc(main) +
            "</strong><small>" +
            sub +
            "</small></span></label></li>";
        });
        if (cs.books.length) html += "</ul>";
        html += "</div>";
      });
      html += "</section>";
    });
    listEl.innerHTML = html;
    listEl.querySelectorAll("input[type=checkbox]").forEach(function (cb) {
      cb.addEventListener("change", function () {
        var b = result.rows[+cb.getAttribute("data-r")].cases[+cb.getAttribute("data-c")].books[+cb.getAttribute("data-b")];
        b.include = cb.checked;
        updateCreateLabel();
        updateScene();
      });
    });
    updateCreateLabel();
    ensureScene();
  }

  function updateCreateLabel() {
    createBtn.textContent = t("create_n", { n: includedCount() });
  }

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
            var target = el("scan-case-" + (shelfId - 1) + "-" + (caseNum - 1));
            if (target) {
              listEl.querySelectorAll(".is-active").forEach(function (n) {
                n.classList.remove("is-active");
              });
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

  restartBtn.addEventListener("click", function () {
    result = null;
    activeCase = null;
    showError("");
    show("upload");
  });

  createBtn.addEventListener("click", function () {
    var name = (nameInput.value || "").trim();
    if (!name) {
      showError(t("err_name"));
      nameInput.focus();
      return;
    }
    var payload = {
      name: name,
      room: (roomInput.value || "").trim(),
      rows: result.rows.map(function (row) {
        return {
          cases: row.cases.map(function (cs) {
            return {
              items: cs.books
                .filter(function (b) {
                  return b.include && b.match;
                })
                .map(function (b) {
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
})();
