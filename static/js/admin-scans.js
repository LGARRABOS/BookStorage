// Admin › Scan queue: live view of every photo scan (queued, running, waiting for an API, ready…).
(function () {
  var root = document.getElementById("scans-admin");
  if (!root) return;
  function parse(name, fb) {
    try {
      return JSON.parse(root.getAttribute(name) || "null") || fb;
    } catch (e) {
      return fb;
    }
  }
  var T = parse("data-i18n", {});
  var me = parseInt(root.getAttribute("data-me"), 10) || 0;
  function t(key, vars) {
    var s = T[key] || key;
    Object.keys(vars || {}).forEach(function (k) {
      s = s.split("{" + k + "}").join(String(vars[k]));
    });
    return s;
  }
  function esc(s) {
    return String(s == null ? "" : s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
  }
  var ACTIVE = { queued: 1, reading: 1, resolving: 1, identifying: 1 };

  function fmtDate(s) {
    var str = String(s || "");
    var iso = str.replace(" ", "T");
    if (!/(Z|[+-]\d\d(:?\d\d)?)$/.test(iso)) iso += "Z";
    var d = new Date(iso);
    if (isNaN(d)) return str;
    return d.toLocaleString(undefined, { day: "2-digit", month: "short", hour: "2-digit", minute: "2-digit" });
  }

  function stateText(j) {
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
        return t("state_ready");
      case "applied":
        return t("state_applied");
      case "failed":
        return t("state_failed", { d: j.error || "" });
      case "dismissed":
        return t("admin.state_dismissed");
    }
    return j.state;
  }

  function render(jobs) {
    var counts = { active: 0, waiting: 0, ready: 0, failed: 0 };
    var html = "";
    jobs.forEach(function (j) {
      if (ACTIVE[j.state]) counts.active++;
      if (j.waiting) counts.waiting++;
      if (j.state === "ready") counts.ready++;
      if (j.state === "failed") counts.failed++;
      var res = "";
      if (j.stats) res = t("state_ready_stats", { m: j.stats.matched, a: j.stats.to_add, u: j.stats.unknown });
      if (j.stats && j.stats.ai_error) res += " · " + t("ai_error_short", { d: j.stats.ai_error });
      if (j.state === "failed" && j.error) res = j.error;
      var action = "";
      if (j.user_id === me && j.state === "ready") action = '<a class="btn btn-primary btn-sm" href="/library/scan?job=' + encodeURIComponent(j.id) + '">' + esc(t("review")) + "</a>";
      else if (j.user_id === me && j.state === "applied" && j.furniture_url) action = '<a class="btn btn-sm" href="' + esc(j.furniture_url) + '">' + esc(t("open_furniture")) + "</a>";
      html +=
        '<tr class="is-' + esc(j.state) + (j.waiting ? " is-waiting" : "") + '">' +
        "<td>" + esc(fmtDate(j.created_at)) + "<small>" + esc(t("admin.photos", { n: j.photo_count })) + (j.provider ? " · " + esc(j.provider) : "") + "</small></td>" +
        "<td>" + esc(j.username || "#" + j.user_id) + "</td>" +
        '<td><span class="scans-state"><span class="scans-dot" aria-hidden="true"></span>' + esc(stateText(j)) + "</span></td>" +
        "<td>" + esc(res) + "</td>" +
        "<td>" + action + "</td></tr>";
    });
    document.getElementById("scans-body").innerHTML = html;
    document.getElementById("scans-table").hidden = !jobs.length;
    document.getElementById("scans-empty").hidden = !!jobs.length;
    document.getElementById("scans-kpis").innerHTML =
      kpi(t("admin.kpi_active"), counts.active) + kpi(t("admin.kpi_waiting"), counts.waiting) + kpi(t("admin.kpi_ready"), counts.ready) + kpi(t("admin.kpi_failed"), counts.failed);
    document.getElementById("scans-updated").textContent = t("admin.updated", { d: new Date().toLocaleTimeString() });
    return counts.active > 0;
  }
  function kpi(label, n) {
    return '<div class="scans-kpi"><span>' + esc(label) + "</span><strong>" + n + "</strong></div>";
  }

  var timer = null;
  function poll() {
    fetch("/api/admin/scans", { headers: { "X-Requested-With": "XMLHttpRequest" } })
      .then(function (r) { return r.json(); })
      .then(function (d) {
        var active = render((d && d.jobs) || []);
        timer = setTimeout(poll, active ? 3000 : 15000);
      })
      .catch(function () {
        timer = setTimeout(poll, 15000);
      });
  }
  var active = render(parse("data-jobs", []));
  timer = setTimeout(poll, active ? 3000 : 15000);
  document.addEventListener("visibilitychange", function () {
    if (!document.hidden) {
      clearTimeout(timer);
      poll();
    }
  });
})();
