// Applies the stored theme before the first paint, so that a dark theme
// does not flash light. Loaded as a classic script from index.html, because
// the Content-Security-Policy forbids inline scripts. Same rule as
// src/lib/theme.ts: "light" or "dark" from localStorage, otherwise the
// system preference.
;(function () {
  var preference = null
  try {
    preference = window.localStorage.getItem('modbusly.theme')
  } catch (e) {
    // Storage unavailable: follow the system.
  }
  var dark =
    preference === 'dark' ||
    (preference !== 'light' && window.matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.classList.toggle('dark', dark)
})()
