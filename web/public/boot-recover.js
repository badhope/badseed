// 旧缓存导致入口脚本加载失败时，自动清一次缓存并打开最新入口（避免白屏/停在旧页）。
(function () {
  var KEY = "bs_boot_recover_at";
  window.__bsBootOk = false;
  function recover(reason) {
    try {
      var last = Number(sessionStorage.getItem(KEY) || "0");
      if (Date.now() - last < 30000) return;
      sessionStorage.setItem(KEY, String(Date.now()));
    } catch (e) {}
    location.replace("/fresh?from=" + encodeURIComponent(reason || "boot"));
  }
  window.addEventListener("error", function (ev) {
    var t = ev && ev.target;
    if (t && t.tagName === "SCRIPT" && t.type === "module") recover("script");
  }, true);
  window.addEventListener("load", function () {
    setTimeout(function () {
      var root = document.getElementById("root");
      if (!window.__bsBootOk && root && root.childElementCount === 0) recover("empty-root");
    }, 1500);
  });
})();
