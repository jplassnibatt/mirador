// Runs before the stylesheet so the first paint uses the stored scheme.
(() => {
  try {
    const stored = localStorage.getItem("mirador.color-scheme");
    if (stored === "light" || stored === "dark") {
      document.documentElement.setAttribute("data-theme", stored);
    }
  } catch {
    // Storage can be unavailable; fall back to the OS preference.
  }
})();
