(function () {
  var root = document.getElementById("library-grid-root");
  if (!root) return;

  var furnitureId = root.getAttribute("data-furniture-id");
  var stage = document.getElementById("library-iso-stage");
  var panel = document.getElementById("library-case-panel");
  var panelTitle = document.getElementById("library-case-panel-title");
  var panelList = document.getElementById("library-case-panel-list");
  var panelPlaceholder = document.getElementById("library-panel-placeholder");
  var caseAdd = document.getElementById("library-case-add");
  var workQ = document.getElementById("library-work-q");
  var workVol = document.getElementById("library-work-volume");
  var workResults = document.getElementById("library-work-results");
  var volumeWrap = document.getElementById("library-volume-wrap");
  var closeBtn = document.getElementById("library-case-panel-close");
  var countEl = document.getElementById("library-iso-count");
  var zoomIn = document.getElementById("library-zoom-in");
  var zoomOut = document.getElementById("library-zoom-out");
  var scanLink = document.getElementById("library-case-scan");

  var i18n = {
    empty: root.getAttribute("data-i18n-empty") || "empty",
    remove: root.getAttribute("data-i18n-remove") || "Remove",
    up: root.getAttribute("data-i18n-up") || "↑",
    down: root.getAttribute("data-i18n-down") || "↓",
    pick: root.getAttribute("data-i18n-pick") || "Pick a cubby",
    panelTitle: root.getAttribute("data-i18n-panel-title") || "Slot",
    volumes: root.getAttribute("data-i18n-volumes") || "volumes",
    move: root.getAttribute("data-i18n-move") || "Move",
    moveTo: root.getAttribute("data-i18n-move-to") || "Move to",
    ok: root.getAttribute("data-i18n-ok") || "OK",
    merge: root.getAttribute("data-i18n-merge") || "Merge into cubby",
    mergeBtn: root.getAttribute("data-i18n-merge-btn") || "Merge",
    mergeHint: root.getAttribute("data-i18n-merge-hint") || "",
    merged: root.getAttribute("data-i18n-merged") || "{n} moved to {c}",
  };

  var SPINE_COLORS = [
    "#2563eb", "#dc2626", "#ea580c", "#7c3aed", "#16a34a",
    "#0891b2", "#ca8a04", "#db2777", "#4f46e5", "#0d9488",
    "#b45309", "#4338ca", "#be123c", "#047857",
  ];

  var VIEW_KEY = "library-view-" + furnitureId;

  function loadSavedView() {
    try {
      var raw = localStorage.getItem(VIEW_KEY);
      if (!raw) return null;
      return JSON.parse(raw);
    } catch (e) {
      return null;
    }
  }

  function saveView() {
    try {
      localStorage.setItem(
        VIEW_KEY,
        JSON.stringify({
          zoom: state.zoom,
          panX: state.panX,
          panY: state.panY,
        })
      );
    } catch (e) {}
  }

  function clampBooks(n) {
    n = parseInt(n, 10);
    if (isNaN(n)) return 8;
    return Math.max(2, Math.min(120, n));
  }

  function cubbyMetrics(booksPerCase) {
    var cap = clampBooks(booksPerCase);
    var slot =
      cap <= 4 ? 15 :
      cap <= 8 ? 12 :
      cap <= 12 ? 10 :
      cap <= 16 ? 8 :
      cap <= 24 ? 7 :
      cap <= 40 ? 5 :
      cap <= 70 ? 4 :
      3;
    return {
      cap: cap,
      slot: slot,
      w: cap * slot + 16,
      h: Math.round(Math.max(110, Math.min(220, (cap * slot + 16) * 0.55 + 90))),
    };
  }

  var savedView = loadSavedView();
  var state = {
    shelves: [],
    placements: [],
    active: null,
    kind: "manga",
    zoom: savedView && savedView.zoom ? savedView.zoom : 1.15,
    panX: savedView && typeof savedView.panX === "number" ? savedView.panX : 0,
    panY: savedView && typeof savedView.panY === "number" ? savedView.panY : 0,
  };
  var searchTimer = null;
  var saveViewTimer = null;
  var drag = {
    active: false,
    moved: false,
    x: 0,
    y: 0,
  };

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function codeFor(label, caseNum, position) {
    return String(label || "?").charAt(0).toUpperCase() + caseNum + "-" + position;
  }

  function caseCode(label, caseNum) {
    return String(label || "?").charAt(0).toUpperCase() + caseNum;
  }

  function hashStr(s) {
    var h = 0;
    var str = String(s || "");
    for (var i = 0; i < str.length; i++) {
      h = (h * 31 + str.charCodeAt(i)) >>> 0;
    }
    return h;
  }

  function spineColor(title, id) {
    return SPINE_COLORS[hashStr(String(title || "") + "#" + String(id || "")) % SPINE_COLORS.length];
  }

  /** Short label for vertical spine text (grid only — no covers). */
  function spineShort(title) {
    var t = String(title || "").trim();
    if (!t) return "";
    var head = t.split(/\s*[—–|]\s*/)[0].trim();
    if (head.length > 11) head = head.slice(0, 10) + "…";
    return head;
  }

  function spineMarkup(p, metrics) {
    var h = hashStr(String(p.title) + String(p.id));
    var width = Math.max(5, metrics.slot - 1);
    var heightPct = 78 + (h % 18);
    var showLabel = metrics.cap <= 6 && width >= 9;
    var style =
      "background-color:" +
      spineColor(p.title, p.id) +
      ";width:" +
      width +
      "px;height:" +
      heightPct +
      "%;";
    var html =
      '<span class="library-iso-spine" style="' +
      style +
      '" title="' +
      esc(p.title) +
      '">';
    if (showLabel) {
      html +=
        '<span class="library-iso-spine-label">' + esc(spineShort(p.title)) + "</span>";
    }
    html += "</span>";
    return html;
  }

  function placementsInCase(shelfId, caseNum) {
    return state.placements
      .filter(function (p) {
        return p.shelf_id === shelfId && p.case_num === caseNum;
      })
      .sort(function (a, b) {
        return a.position - b.position;
      });
  }

  function maxCases() {
    var n = 0;
    state.shelves.forEach(function (s) {
      if (s.case_count > n) n = s.case_count;
    });
    return n;
  }

  function applyView() {
    var world = stage && stage.querySelector(".library-iso-world");
    if (!world) return;
    world.style.transform =
      "translate(" +
      state.panX +
      "px," +
      state.panY +
      "px) scale(" +
      state.zoom +
      ")";
    clearTimeout(saveViewTimer);
    saveViewTimer = setTimeout(saveView, 400);
  }

  var scene3d = null;
  var VIEW3D_KEY = "library-3d-view-" + furnitureId;

  function init3d() {
    return import("/static/js/library-scene.js?v=1")
      .then(function (mod) {
        scene3d = mod.createLibraryScene(stage, {
          interactive: true,
          onPick: function (shelfId, caseNum, label) {
            openCase(shelfId, caseNum, label);
          },
          loadView: function () {
            try {
              return JSON.parse(localStorage.getItem(VIEW3D_KEY) || "null");
            } catch (e) {
              return null;
            }
          },
          saveView: function (v) {
            try {
              if (v) localStorage.setItem(VIEW3D_KEY, JSON.stringify(v));
              else localStorage.removeItem(VIEW3D_KEY);
            } catch (e) {}
          },
        });
        stage.classList.add("is-3d");
      })
      .catch(function (err) {
        // No WebGL (or module failed): keep the flat CSS bookcase.
        if (window.console) console.warn("[library] 3D view unavailable:", err);
        scene3d = null;
      });
  }

  function refreshSelection() {
    if (scene3d) scene3d.setActive(state.active);
    else renderGrid();
  }

  function renderGrid() {
    if (countEl) {
      countEl.textContent = String(state.placements.length);
    }
    if (scene3d) {
      scene3d.update(state.shelves, state.placements, state.active);
      return;
    }
    if (!state.shelves.length) {
      stage.innerHTML = '<p class="library-empty">—</p>';
      return;
    }

    var html = '<div class="library-iso-world"><div class="library-iso-grid">';
    var axisW = 88;
    state.shelves.forEach(function (shelf) {
      var m = cubbyMetrics(shelf.books_per_case || 8);
      if (m.w > axisW) axisW = m.w;
      html += '<div class="library-iso-row">';
      html += '<div class="library-iso-row-label">' + esc(shelf.label) + "</div>";
      html += '<div class="library-iso-cubbies">';
      for (var c = 1; c <= shelf.case_count; c++) {
        var items = placementsInCase(shelf.id, c);
        var filled = items.length > 0;
        var selected =
          state.active &&
          state.active.shelfId === shelf.id &&
          state.active.caseNum === c;
        html +=
          '<button type="button" class="library-iso-cubby' +
          (filled ? " is-filled" : " is-empty") +
          (selected ? " is-selected" : "") +
          '" style="--cubby-w:' +
          m.w +
          "px;--cubby-h:" +
          m.h +
          'px" data-shelf-id="' +
          shelf.id +
          '" data-case-num="' +
          c +
          '" data-label="' +
          esc(shelf.label) +
          '" aria-label="' +
          esc(caseCode(shelf.label, c)) +
          (filled ? "" : " (" + esc(i18n.empty) + ")") +
          '">';
        html += '<span class="library-iso-cubby-box">';
        html +=
          '<span class="library-iso-cubby-code">' +
          esc(caseCode(shelf.label, c)) +
          "</span>";
        if (filled) {
          html += '<span class="library-iso-spines">';
          items.slice(0, m.cap).forEach(function (p) {
            html += spineMarkup(p, m);
          });
          if (items.length > m.cap) {
            html +=
              '<span class="library-iso-spine-more" title="+' +
              (items.length - m.cap) +
              '">+</span>';
          }
          html += "</span>";
        }
        html += "</span></button>";
      }
      html += "</div></div>";
    });
    html += "</div>";

    var cols = maxCases();
    if (cols > 0) {
      html +=
        '<div class="library-iso-axis" style="--cubby-w:' +
        axisW +
        'px" aria-hidden="true">';
      for (var i = 1; i <= cols; i++) {
        html += "<span>" + i + "</span>";
      }
      html += "</div>";
    }
    html += "</div>";

    stage.innerHTML = html;
    applyView();

    stage.querySelectorAll(".library-iso-cubby").forEach(function (btn) {
      btn.addEventListener("click", function (e) {
        if (drag.moved) {
          e.preventDefault();
          e.stopPropagation();
          return;
        }
        openCase(
          parseInt(btn.getAttribute("data-shelf-id"), 10),
          parseInt(btn.getAttribute("data-case-num"), 10),
          btn.getAttribute("data-label")
        );
      });
    });

  }

  function setPanelOpen(open) {
    if (panelPlaceholder) panelPlaceholder.hidden = open;
    if (panelList) panelList.hidden = !open;
    if (caseAdd) caseAdd.hidden = !open;
    if (closeBtn) {
      closeBtn.hidden = !open;
    }
    if (panel) {
      panel.classList.toggle("is-docked-closed", false);
    }
  }

  function openCase(shelfId, caseNum, label) {
    state.active = { shelfId: shelfId, caseNum: caseNum, label: label };
    panelTitle.textContent = caseCode(label, caseNum);
    setPanelOpen(true);
    if (scanLink) {
      scanLink.href =
        "/library/scan?furniture=" + encodeURIComponent(furnitureId) + "&row=" + encodeURIComponent(label || "") + "&case=" + caseNum;
      scanLink.hidden = false;
    }
    renderPanelList();
    refreshSelection();
    workQ.value = "";
    workResults.innerHTML = "";
    if (workVol) workVol.value = "1";
    setKind(state.kind);
    if (window.matchMedia("(max-width: 900px)").matches && panel) {
      panel.scrollIntoView({ behavior: "smooth", block: "nearest" });
    }
  }

  function closePanel() {
    state.active = null;
    panelTitle.textContent = i18n.panelTitle;
    setPanelOpen(false);
    if (scanLink) scanLink.hidden = true;
    if (panelList) panelList.innerHTML = "";
    refreshSelection();
  }

  function renderPanelList() {
    if (!state.active || !panelList) return;
    var items = placementsInCase(state.active.shelfId, state.active.caseNum);
    if (!items.length) {
      panelList.innerHTML =
        '<p class="library-empty">' + esc(i18n.empty) + "</p>";
      return;
    }
    var html = "";
    items.forEach(function (p) {
      html += '<div class="library-placement-item">';
      if (p.image_path) {
        html += '<img src="' + esc(p.image_path) + '" alt="">';
      } else {
        html +=
          '<span style="width:36px;height:52px;border-radius:4px;background:' +
          (scene3d ? scene3d.colorFor(p.title) : spineColor(p.title, p.id)) +
          '"></span>';
      }
      html += '<div class="meta"><strong>' + esc(p.title) + "</strong>";
      html +=
        '<div class="sub"><span class="library-code">' +
        esc(p.code) +
        "</span> · " +
        esc(p.media_kind) +
        (p.volume ? " T" + p.volume : "") +
        "</div></div>";
      html += '<div class="library-placement-actions">';
      html +=
        '<button type="button" class="btn btn-secondary btn-sm" data-move="up" data-id="' +
        p.id +
        '">' +
        esc(i18n.up) +
        "</button>";
      html +=
        '<button type="button" class="btn btn-secondary btn-sm" data-move="down" data-id="' +
        p.id +
        '">' +
        esc(i18n.down) +
        "</button>";
      html +=
        '<button type="button" class="btn btn-secondary btn-sm" data-move-open="' +
        p.id +
        '">' +
        esc(i18n.move) +
        "</button>";
      html +=
        '<button type="button" class="btn btn-danger btn-sm" data-remove="' +
        p.id +
        '">' +
        esc(i18n.remove) +
        "</button>";
      html += "</div>";
      html +=
        '<div class="library-move-row" data-move-row="' +
        p.id +
        '" hidden><label><span>' +
        esc(i18n.moveTo) +
        '</span><select data-move-target="' +
        p.id +
        '">' +
        caseOptions() +
        '</select></label><button type="button" class="btn btn-primary btn-sm" data-move-go="' +
        p.id +
        '">' +
        esc(i18n.ok) +
        "</button></div>";
      html += "</div>";
    });
    html +=
      '<div class="library-merge"><label><span>' +
      esc(i18n.merge) +
      '</span><select id="library-merge-target">' +
      caseOptions() +
      '</select></label><button type="button" class="btn btn-secondary btn-sm" id="library-merge-go">' +
      esc(i18n.mergeBtn) +
      "</button>" +
      (i18n.mergeHint ? "<small>" + esc(i18n.mergeHint) + "</small>" : "") +
      "</div>";
    panelList.innerHTML = html;
    panelList.querySelectorAll("[data-move-open]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var row = panelList.querySelector('[data-move-row="' + btn.getAttribute("data-move-open") + '"]');
        if (row) row.hidden = !row.hidden;
      });
    });
    panelList.querySelectorAll("[data-move-go]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var id = btn.getAttribute("data-move-go");
        var sel = panelList.querySelector('[data-move-target="' + id + '"]');
        var t = parseTarget(sel && sel.value);
        if (!t) return;
        patchPlacement(parseInt(id, 10), { shelf_id: t.shelfId, case_num: t.caseNum });
      });
    });
    var mergeGo = document.getElementById("library-merge-go");
    if (mergeGo) {
      mergeGo.addEventListener("click", function () {
        var t = parseTarget(document.getElementById("library-merge-target").value);
        if (!t || !state.active) return;
        mergeGo.disabled = true;
        var from = state.active;
        fetch("/api/library/cases/merge", {
          method: "POST",
          headers: { "Content-Type": "application/json", "X-Requested-With": "XMLHttpRequest" },
          body: JSON.stringify({ from_shelf_id: from.shelfId, from_case: from.caseNum, to_shelf_id: t.shelfId, to_case: t.caseNum }),
        })
          .then(function (r) {
            return r.json();
          })
          .then(function () {
            return load().then(function () {
              openCase(t.shelfId, t.caseNum, t.label);
            });
          })
          .catch(function () {
            mergeGo.disabled = false;
          });
      });
    }
    panelList.querySelectorAll("[data-move]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        patchPlacement(parseInt(btn.getAttribute("data-id"), 10), {
          move: btn.getAttribute("data-move"),
        });
      });
    });
    panelList.querySelectorAll("[data-remove]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        deletePlacement(parseInt(btn.getAttribute("data-remove"), 10));
      });
    });
  }

  // Every other cubby of this bookcase, as <option value="shelfId:caseNum">A3</option>.
  function caseOptions() {
    var html = "";
    state.shelves.forEach(function (s) {
      for (var c = 1; c <= s.case_count; c++) {
        if (state.active && s.id === state.active.shelfId && c === state.active.caseNum) continue;
        var n = placementsInCase(s.id, c).length;
        html +=
          '<option value="' + s.id + ":" + c + '">' + esc(caseCode(s.label, c)) + (n ? " (" + n + ")" : "") + "</option>";
      }
    });
    return html;
  }

  function parseTarget(v) {
    var m = /^(\d+):(\d+)$/.exec(v || "");
    if (!m) return null;
    var shelfId = +m[1];
    var label = "";
    state.shelves.forEach(function (s) {
      if (s.id === shelfId) label = s.label;
    });
    return { shelfId: shelfId, caseNum: +m[2], label: label };
  }

  function load() {
    return fetch("/api/library/furniture/" + encodeURIComponent(furnitureId), {
      headers: { "X-Requested-With": "XMLHttpRequest" },
    })
      .then(function (r) {
        return r.json();
      })
      .then(function (data) {
        state.shelves = data.shelves || [];
        state.placements = data.placements || [];
        renderGrid();
        if (state.active) renderPanelList();
      });
  }

  function patchPlacement(id, body) {
    fetch("/api/library/placements/" + id, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Requested-With": "XMLHttpRequest",
      },
      body: JSON.stringify(body),
    }).then(function () {
      return load();
    });
  }

  function deletePlacement(id) {
    fetch("/api/library/placements/" + id + "/delete", {
      method: "POST",
      headers: { "X-Requested-With": "XMLHttpRequest" },
    }).then(function () {
      return load();
    });
  }

  function setKind(kind) {
    state.kind = kind;
    document.querySelectorAll(".library-case-add-tabs [data-kind]").forEach(function (b) {
      b.classList.toggle("is-active", b.getAttribute("data-kind") === kind);
    });
    if (volumeWrap) volumeWrap.style.display = "none";
  }

  var searchSeq = 0;

  function searchWorks(q) {
    if (!q) {
      workResults.innerHTML = "";
      searchSeq += 1;
      return;
    }
    var seq = ++searchSeq;
    fetch(
      "/api/library/works?kind=" +
        encodeURIComponent(state.kind) +
        "&q=" +
        encodeURIComponent(q),
      { headers: { "X-Requested-With": "XMLHttpRequest" } }
    )
      .then(function (r) {
        return r.json();
      })
      .then(function (data) {
        if (seq !== searchSeq) return;
        var results = data.results || [];
        if (!results.length) {
          workResults.innerHTML = "";
          return;
        }
        var html = "";
        results.forEach(function (it) {
          html +=
            '<li><button type="button" data-id="' +
            it.id +
            '" data-volume="' +
            (it.volume || 1) +
            '">' +
            esc(it.title) +
            (it.volume ? " · T" + it.volume : "") +
            "</button></li>";
        });
        workResults.innerHTML = html;
        workResults.querySelectorAll("button").forEach(function (btn) {
          btn.addEventListener("click", function () {
            if (!state.active) return;
            var volume =
              parseInt(workVol && workVol.value ? workVol.value : "1", 10) || 1;
            if (state.kind === "bd" || state.kind === "manga") {
              volume = parseInt(btn.getAttribute("data-volume"), 10) || 1;
            }
            fetch("/api/library/placements", {
              method: "POST",
              headers: {
                "Content-Type": "application/json",
                "X-Requested-With": "XMLHttpRequest",
              },
              body: JSON.stringify({
                shelf_id: state.active.shelfId,
                case_num: state.active.caseNum,
                media_kind: state.kind,
                work_id: parseInt(btn.getAttribute("data-id"), 10),
                volume: volume,
              }),
            }).then(function (r) {
              return r.json().then(function (data) {
                if (!r.ok || (data && data.ok === false)) {
                  alert(data && data.error ? data.error : "Error");
                  return;
                }
                workQ.value = "";
                workResults.innerHTML = "";
                return load();
              });
            });
          });
        });
      });
  }

  document.querySelectorAll(".library-case-add-tabs [data-kind]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      setKind(btn.getAttribute("data-kind"));
      if (workQ.value) searchWorks(workQ.value.trim());
    });
  });

  if (workQ) {
    workQ.addEventListener("input", function () {
      clearTimeout(searchTimer);
      var q = workQ.value.trim();
      searchTimer = setTimeout(function () {
        searchWorks(q);
      }, 220);
    });
  }

  if (closeBtn) closeBtn.addEventListener("click", closePanel);

  if (zoomIn) {
    zoomIn.addEventListener("click", function () {
      if (scene3d) return scene3d.zoomIn();
      state.zoom = Math.min(2.4, Math.round((state.zoom + 0.12) * 100) / 100);
      applyView();
    });
  }
  if (zoomOut) {
    zoomOut.addEventListener("click", function () {
      if (scene3d) return scene3d.zoomOut();
      state.zoom = Math.max(0.45, Math.round((state.zoom - 0.12) * 100) / 100);
      applyView();
    });
  }

  if (stage) {
    stage.addEventListener(
      "wheel",
      function (e) {
        if (scene3d) return;
        e.preventDefault();
        var delta = e.deltaY > 0 ? -0.08 : 0.08;
        state.zoom = Math.max(
          0.45,
          Math.min(2.4, Math.round((state.zoom + delta) * 100) / 100)
        );
        applyView();
      },
      { passive: false }
    );

    stage.addEventListener("pointerdown", function (e) {
      if (scene3d || e.button !== 0) return;
      drag.active = true;
      drag.moved = false;
      drag.x = e.clientX;
      drag.y = e.clientY;
      try {
        stage.setPointerCapture(e.pointerId);
      } catch (err) {}
      stage.classList.add("is-panning");
    });

    stage.addEventListener("pointermove", function (e) {
      if (!drag.active) return;
      var dx = e.clientX - drag.x;
      var dy = e.clientY - drag.y;
      if (!drag.moved && Math.hypot(dx, dy) < 6) return;
      drag.moved = true;
      state.panX += dx;
      state.panY += dy;
      drag.x = e.clientX;
      drag.y = e.clientY;
      applyView();
    });

    function endPan(e) {
      if (!drag.active) return;
      drag.active = false;
      stage.classList.remove("is-panning");
      try {
        stage.releasePointerCapture(e.pointerId);
      } catch (err) {}
      // Keep drag.moved true until click handlers run, then clear.
      setTimeout(function () {
        drag.moved = false;
      }, 0);
    }

    stage.addEventListener("pointerup", endPan);
    stage.addEventListener("pointercancel", endPan);
  }

  var resetBtn = document.getElementById("library-view-reset");
  if (resetBtn) {
    resetBtn.addEventListener("click", function () {
      if (scene3d) {
        scene3d.resetView();
        return;
      }
      state.zoom = 1.15;
      state.panX = 0;
      state.panY = 0;
      applyView();
    });
  }

  setPanelOpen(false);
  init3d().then(load);
})();