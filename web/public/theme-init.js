// Runs before first paint so a saved manual theme does not flash. Kept as a
// separate file because the CSP forbids inline scripts.
try {
  var t = localStorage.getItem('devops-theme');
  if (t === 'light' || t === 'dark') document.documentElement.setAttribute('data-theme', t);
  // LAUN-235: the look (Paper, Terminal; none is Linear), mirrored from the server by src/lib/theme.ts.
  var l = localStorage.getItem('launchpad-look');
  if (l === 'paper' || l === 'terminal') document.documentElement.setAttribute('data-look', l);
  // LAUN-297: the display preferences (font size, underlined links, pointer cursor), mirrored by src/lib/prefs.ts.
  var f = localStorage.getItem('launchpad-font-size');
  if (f === 'small' || f === 'large') document.documentElement.setAttribute('data-font-size', f);
  if (localStorage.getItem('launchpad-underline-links'))
    document.documentElement.setAttribute('data-underline-links', '');
  if (localStorage.getItem('launchpad-pointer-cursor'))
    document.documentElement.setAttribute('data-pointer', '');
  // LAUN-354: compact rows.
  if (localStorage.getItem('launchpad-density') === 'compact')
    document.documentElement.setAttribute('data-density', 'compact');
} catch (e) {
  /* storage blocked: follow the OS */
}
