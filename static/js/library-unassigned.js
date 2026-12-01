// Library › Not placed: select volumes and delete them from the collection.
(function () {
  var bar = document.getElementById("unassigned-bar");
  if (!bar) return;
  var countEl = document.getElementById("unassigned-count");
  var delBtn = document.getElementById("unassigned-delete");
  var cancelBtn = document.getElementById("unassigned-cancel");
  var T = {
    del: bar.getAttribute("data-i18n-delete") || "Delete ({n})",
    confirm: bar.getAttribute("data-i18n-confirm") || "Delete {n}?",
    error: bar.getAttribute("data-i18n-error") || "Error",
  };
  var armed = false;

  function boxes() {
    return Array.prototype.slice.call(document.querySelectorAll(".library-unassigned-list input[type=checkbox][data-id]"));
  }
  function selected() {
    return boxes().filter(function (b) {
      return b.checked;
    });
  }
  function fmt(s, n) {
    return s.split("{n}").join(String(n));
  }
  function update() {
    var n = selected().length;
    bar.hidden = n === 0;
    if (n === 0) armed = false;
    delBtn.textContent = fmt(armed ? T.confirm : T.del, n);
    delBtn.classList.toggle("is-armed", armed);
    cancelBtn.hidden = !armed;
    countEl.textContent = "";
    document.querySelectorAll("[data-select-all]").forEach(function (all) {
      var kind = all.getAttribute("data-select-all");
      var mine = boxes().filter(function (b) {
        return b.getAttribute("data-kind") === kind;
      });
      var on = mine.filter(function (b) {
        return b.checked;
      }).length;
      all.checked = on > 0 && on === mine.length;
      all.indeterminate = on > 0 && on < mine.length;
    });
  }

  document.addEventListener("change", function (e) {
    var t = e.target;
    if (!t || t.type !== "checkbox") return;
    if (t.hasAttribute("data-select-all")) {
      var kind = t.getAttribute("data-select-all");
      boxes().forEach(function (b) {
        if (b.getAttribute("data-kind") === kind) b.checked = t.checked;
      });
    }
    armed = false;
    update();
  });

  cancelBtn.addEventListener("click", function () {
    armed = false;
    update();
  });

  delBtn.addEventListener("click", function () {
    var sel = selected();
    if (!sel.length) return;
    // First click asks for confirmation in place (no browser dialog), second click deletes.
    if (!armed) {
      armed = true;
      update();
      return;
    }
    delBtn.disabled = true;
    fetch("/api/library/unassigned/delete", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Requested-With": "XMLHttpRequest" },
      body: JSON.stringify({
        items: sel.map(function (b) {
          return { kind: b.getAttribute("data-kind"), id: parseInt(b.getAttribute("data-id"), 10) };
        }),
      }),
    })
      .then(function (r) {
        return r.json().then(function (d) {
          if (!r.ok || !d.ok) throw d;
          window.location.reload();
        });
      })
      .catch(function () {
        delBtn.disabled = false;
        armed = false;
        countEl.textContent = T.error;
        update();
        countEl.textContent = T.error;
      });
  });

  update();
})();
