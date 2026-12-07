// Applies the saved theme & font settings before first paint. A plain (non-module)
// script loaded from a file because the CSP forbids inline scripts. Wrapped so its
// variables stay out of the global scope.
(function () {
  try {
    var raw = localStorage.getItem('dhtviz.settings.v1')
    var lightSet = { paper: 1, lcd: 1, mono: 1 }
    var darkSet = { midnight: 1, vt320: 1, phosphor: 1, blueprint: 1 }
    var el = document.documentElement
    if (raw) {
      var s = JSON.parse(raw)
      if (s && typeof s === 'object') {
        var dark = typeof matchMedia === 'function' && matchMedia('(prefers-color-scheme: dark)').matches
        var sl = lightSet[s.systemLight] ? s.systemLight : 'paper'
        var sd = darkSet[s.systemDark] ? s.systemDark : 'midnight'
        var t = s.theme
        var act = t === 'system' || (!lightSet[t] && !darkSet[t]) ? (dark ? sd : sl) : t
        if (t === 'system' && sl === 'paper' && sd === 'midnight') {
          delete el.dataset.theme
          delete el.dataset.palette
        } else {
          el.dataset.theme = lightSet[act] ? 'light' : 'dark'
          if (act !== 'paper' && act !== 'midnight') el.dataset.palette = act
        }
        if (s.font === 'mono') el.dataset.font = 'mono'
        return
      }
    }
    var legacy = localStorage.getItem('theme')
    if (legacy === 'light' || legacy === 'dark') el.dataset.theme = legacy
  } catch (e) { /* storage blocked: follow the system theme */ }
})()
