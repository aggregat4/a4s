// The browser accepts markup and script addresses only from Trusted Types
// policies. The captcha widget passes plain strings, so on the page that shows
// it this default policy accepts what the widget needs: the markup of its own
// templates, and the worker it starts from a blob. Load this before the widget.
window.trustedTypes?.createPolicy("default", {
  createHTML: (markup) => markup,
  createScriptURL: (url) => (url.startsWith(`blob:${location.origin}/`) ? url : null),
});
