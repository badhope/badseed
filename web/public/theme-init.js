// 首帧前应用主题（默认深林墨夜），避免刷新时闪旧主题。
try {
  var t = localStorage.getItem("bs_theme");
  document.documentElement.setAttribute("data-theme", t === "light" ? "light" : "dark");
} catch (e) {}
