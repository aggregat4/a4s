# Design kept for later: note controls as icons in the margin

Status: not built. Considered on 2027-01-02 with the note controls of
[the spec's §9](../notes-spec.md#9-ui), for a day when a more subdued look is
wanted.

![The note's text starts at the top of its column, with three icons in its right margin](margin-icons-closed.png)

![The details open beside the icons, over the text](margin-icons-open.png)

## What it is

In windows wider than 1100 px, Write, Attach and Details are icons stacked in
the note's right margin, which is always free, in place of the bar with
buttons. The date is a quiet line above the title. Narrower windows and phones
have no such margin and keep the bar. Where the details always show beside the
note, the Details icon goes.

## For and against

- For: the text starts about 33 px higher, level with the search box, and
  nothing but the date is above it. It looks calmer.
- Against: a paper clip and an ⓘ have to be guessed or hovered over, and
  a tooltip does not exist on touch screens. The controls would also look
  different on a phone and on a desktop.

We chose clear buttons: usability before looks.

## If it is built

- Each icon keeps its word as its accessible name, and as its tooltip.
- The details and their behaviour stay the same; only the bar's styles and the
  buttons' contents change.
- The icons are drawn in a 20 × 20 box with a 1.5 stroke, round ends and no
  fill:

```html
<!-- Write -->
<path d="M3 7V3h4M13 3h4v4M17 13v4h-4M7 17H3v-4M6.5 10h7" />
<!-- Attach -->
<path d="M14 6.5v7a4 4 0 0 1-8 0V6a2.7 2.7 0 0 1 5.4 0v7a1.3 1.3 0 0 1-2.6 0V7" />
<!-- Details -->
<path d="M10 2.5a7.5 7.5 0 1 0 0 15 7.5 7.5 0 0 0 0-15M10 9v5M10 6v.2" />
```
