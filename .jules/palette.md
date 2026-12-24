## 2026-12-24 - A Label on a Plain Span Is Not Read, So Never Hide the Text It Stands In For

**Learning:** The Providers and Installations band pictures put the whole row in `aria-label` on a `<span class="name">` and marked the visible note `aria-hidden`. A `<span>` has the generic role, where ARIA prohibits a name, so the label may be ignored; the note was hidden as well, which left a screen reader with the row's name and none of its figures.
**Action:** Where the words are already on the page, leave them readable and hide only the drawing. Use `aria-label` on elements with a role that takes a name (a button, an input, `role="img"`), and never pair it with `aria-hidden` on the only copy of a value.
