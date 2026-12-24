// 首帧前应用主题，避免深色模式刷新时白屏闪一下。
try {
  var t = localStorage.getItem("bs_theme");
  if (t) document.documentElement.setAttribute("data-theme", t);
} catch (e) {}
