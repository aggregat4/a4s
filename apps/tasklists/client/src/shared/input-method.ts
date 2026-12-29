/**
 * Whether an input method, as used for Japanese or Chinese, takes this key for
 * itself: Enter accepts the text being composed, Escape dismisses suggestions.
 * The app must then leave the key alone.
 *
 * `keyCode` is deprecated, but `isComposing` is not enough: Safari ends the
 * composition before it sends the key that accepted it.
 */
export function isInputMethodKey(event: KeyboardEvent): boolean {
  return event.keyCode === 229;
}
