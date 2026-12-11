# Template visualizers: buttons and links in cells

Status: awaiting approval, 2026-12-10.

## Intent

A column should be able to show controls, not only text. The main case is
jumping straight from a record to another view of it: a **Timeline** button
on a span ID opens the waterfall, an **Aggregate** button on an operation
name opens the aggregate view. A button is more useful than today's
underlined ID. Links to outside sites (a commit on GitHub, a dashboard) come
with it for free.

The user writes the HTML. loghorn is single-user, and field settings come
only from the user's own config folder (a repo's `.config/loghorn` is no
longer read; see `repoConfigNotice` in `migrate.go`), so the template is the
user's own code and is not filtered. **Record values** are untrusted (any
process can send logs) and must never be able to add markup or script.

## Goals

- A user can define named templates of HTML (buttons, links, any markup)
  and pick one as a field's visualizer.
- A template's `{value}` placeholder is replaced by the cell's value,
  escaped for where it sits; the user never picks an encoding.
- Links to the trace and aggregate views work from a template as plain
  same-page URLs and open the view in place, like today's built-in links.
- loghorn ships meaningful built-in templates, and the fields that today
  link to the trace view by hard-coded path get them as their default
  visualizer.

## Non-goals (first pass)

- Placeholders other than `{value}`. No other fields of the record, no page
  state. (A later pass could add `{other.path}`; it needs the server to
  fetch fields that aren't shown, since a hidden column isn't fetched today.)
- Templates in the record detail, the trace view or the aggregate view. They
  apply where `visualize()` renders a table cell (results and group tables).
- Filtering or restricting the template's own markup.
- Conditional templates (e.g. "only on root spans"). The aggregate link
  no longer needs one: it is keyed on the trace ID (see Links and buttons).
- The new trace-as-rows view (a trace's spans in tree order, each shown as a
  Samples row). It is its own project; this design only leaves room for its
  button on `trace_id`.

## Anti-goals

- A record value that reaches the DOM as HTML, or runs as script. This
  would break the page's rule that log data reaches the DOM only through
  `textContent` or attributes (header comment of `app.js`).
- An encoding choice the user can get wrong.

## Constraints from the code today

- `visualize(cell, column)` (`internal/web/static/app.js`) renders a cell by
  `column.visualizer`. The valid names are `schema.validVisualizers`
  (`internal/schema/saved.go`) and the page's `VISUALIZERS` list.
  `defaultVisualizer` in `app.js` mirrors `schema.DefaultVisualizer`.
- Trace and aggregate links are hard-coded: `traceLinked` wraps cells of
  `TRACE_PATHS` (`trace_id`, `trace`) and `SPAN_PATHS` (`span_id`, `spanId`,
  `parent_span_id`), whatever their visualizer; `aggLinked` adds ∑ to a
  root span's `name` (it needs `row.spanRoot`).
- The views have deep links: `?trace=…&span=…` and `?agg=<name>&aggapp=…`
  (`crumbFromURL` in `nav.js`). Opening one must go through `openTrace` /
  `openAggregate` so history and breadcrumbs stay right (`navState`,
  `syncNav`).
- Field settings in `fields-<source>.toml` apply to every record of that
  source; a field save sends only what the user changed.
- Global config lives under the svcconf base (`Book.Base`), e.g.
  `<base>/queries.toml`. Tests must not touch the real `~/.config/loghorn`.
- Cells sit inside a row whose click toggles the detail; controls in a cell
  must `stopPropagation`.

## Approaches

- **A. A template on each field.** The HTML is a `template` setting beside
  `visualizer` in `fields-<source>.toml`, edited in the field menu. Simplest,
  but the same button on several fields, sources or apps means pasted copies
  that drift.
- **B. Named templates chosen as visualizers.** Templates live in one global
  list; each shows in the visualizer picker. One edit fixes every field that
  uses it, and the built-in trace/span/aggregate links become shipped
  templates instead of special cases. Costs a small template editor.

**Picked: B** (the user's choice). The reuse case is the main one: the same
button belongs on every ID-like field. `{value}` alone is enough for that,
since `?span={value}` opens a span's trace by itself.

## Design

### Storage and API

- `<base>/templates.toml` holds the user's templates:

  ```toml
  [[template]]
  id = "github-commit"        # stable; fields refer to it
  label = "GitHub commit"     # shown in the picker
  html = '<a class="lh-btn" href="https://github.com/acme/shop/commit/{value}">{value}</a>'
  ```

- Built-in templates are compiled in, not written to the file, and are
  read-only (the editor offers "duplicate"). Their ids start with `lh-`; a
  user id may not.
- `GET /api/templates` returns built-ins then the user's;
  `PUT /api/templates` replaces the user's list (single user; the page
  re-reads after a save). The server validates ids (unique, slug-like,
  not `lh-`), non-empty label, and the placeholder rules it can check
  without an HTML parser: every `{…}` is `{value}`, `{{`/`}}` for literal
  braces. *(My call: a whole-list PUT rather than per-template endpoints.)*
- A field picks a template with `visualizer = "template:<id>"`.
  `validateField` accepts that form when `<id>` is slug-like. A field naming
  a template that no longer exists renders as `raw`, with a title saying
  which template is missing. *(My call: lenient, so deleting a template
  never breaks schema loading.)*

### Rendering (`visualize`, new module `template.js`)

- Each template is parsed once, into an inert `<template>` element (its
  `innerHTML` is the author's HTML), and cached by id until the list
  reloads.
- `<script>` elements are dropped from the parsed template (decided): a
  cloned script would run once for every cell drawn, and once per keystroke
  in the editor's preview. The editor says so when the HTML holds one. All
  other markup, inline `on*` handlers included, is kept as written.
- Per cell: clone the content, then walk it and fill `{value}` by position:
  - **Text node:** split around the placeholder; the value is a new text
    node.
  - **Ordinary attribute:** string replace, then `setAttribute`.
  - **URL attribute** (`href`, `data-href`, `src`, `action`):
    - placeholder after the start (in path, query or fragment):
      the value is `encodeURIComponent`-ed;
    - placeholder at the start (the value is the URL's beginning): the
      value is inserted as-is;
    - either way, the finished URL must be same-page (starts with `?` or
      `#`) or http(s) by `safeURL`, else the attribute is removed.
  - **`on*` attribute, or text inside `<script>`/`<style>`:** a placeholder
    here is refused: the cell renders as `raw` with a title naming the
    problem. The editor reports the same error before saving.
- **`{value:N}`** (decided) is the value's first N characters, followed by
  `…` when it was longer. In text it becomes a node whose title and
  `data-full` hold the whole value, so hovering shows the full ID and
  `cellCopyText` copies it in full. In an attribute it is the clipped
  text (URLs should use `{value}`). The server's placeholder check accepts
  `{value}` and `{value:N}` with N from 1 to 999.
- A null value, or a cell marked `bad`, renders as today (empty, or the
  `bad` span); the template is not used.
- Clicks inside a template cell `stopPropagation`, so they don't toggle the
  row's detail.
- `cellCopyText` copies the cell's visible text, as for any cell.

### Links and buttons

- `<a href>` and any element with `data-href` (e.g. `<button>`) are
  handled by one click listener on the cell:
  - Same-page URL with `trace`/`span`: `openTrace({trace, span})`.
  - Same-page URL with `agg`: `openAggregate({name, app})`, `app` from
    `aggapp` or, absent, the page's app (`""` under All).
  - Same-page URL with `aggtrace=<trace id>` (new, decided): the aggregate
    of the operation that trace belongs to. A new endpoint (e.g.
    `GET /api/aggregate/root?trace=`) returns the trace's root span name and
    app; the page then calls `openAggregate({name, app})`, which writes the
    usual `?agg=…&aggapp=…` URL, so reload and history work as today. A
    trace with no root span in the store gets the view's error banner. A
    deep link with `aggtrace` resolves the same way at load. This works on
    every span of a trace and on any log carrying a trace ID, and the app
    comes from the record rather than from the page.
  - Any other same-page URL: normal navigation (a full load; this lets a
    template link to a `?q=` query).
  - External URL: a new tab, `noopener noreferrer`.
- `app.css` gets an `.lh-btn` class (a compact button that fits a table
  row) for templates to use; built-ins use it.

### Built-in templates and defaults

| id | label | html (sketch) |
|---|---|---|
| `lh-trace` | Trace | `{value:8} <a class="lh-btn" href="?trace={value}" title="open this trace">⏱ Timeline</a> <a class="lh-btn" href="?aggtrace={value}" title="aggregate this trace's operation">∑ Aggregate</a>` |
| `lh-span` | Span timeline | `<a class="lh-btn" href="?span={value}" title="open span {value} in its trace">⏱ Timeline</a>` (the button replaces the ID; the ID is in the title) |
| `lh-aggregate` | Aggregate by name | `{value} <a class="lh-btn" href="?agg={value}" title="aggregate this operation">∑</a>` (for fields the user knows hold root operation names) |

- `DefaultVisualizer` (Go and its JS mirror) returns `template:lh-trace` for
  `trace_id` and `trace`, and `template:lh-span` for `span_id`, `spanId` and
  `parent_span_id`. `TRACE_PATHS`, `SPAN_PATHS` and the ID branch of
  `traceLinked` go away. On span ID fields the Timeline button replaces
  the ID (decided).
- A visualizer chosen on one of those paths wins: `raw` shows the plain
  value with no button (decided).
- **One-time reset of old saved `raw` on the ID paths** (decided). Saved
  `raw` on `trace_id`, `trace`, `span_id`, `spanId` and `parent_span_id`
  was mostly never chosen: before 2026-11-21 (commit 65a316c) the schema
  panel saved every field's visualizer, and `raw` was the default for
  `trace` and `spanId`. So serve clears it once: for every
  `fields-<source>.toml` under the svcconf base, a `visualizer = "raw"` on
  those five paths is removed (the field's other settings stay), and a
  marker in the base records that the reset ran. After that, a `raw` the
  user picks is kept. It can't be a read-time rule ("treat `raw` as unset"),
  because then the user could never turn the buttons off. Any other saved
  visualizer is left alone. *(My call: a rewrite with a marker, run at
  serve's start before the web server; a failure is logged and retried on
  the next start, never fatal.)*
- The root-span ∑ on `name` is removed (decided): `aggLinked`, its branch in
  `traceLinked`, and the `.agg-link` handling in `cellCopyText`. It was
  hard to click and only showed on some rows; `lh-trace`'s Aggregate button
  replaces it. `row.spanRoot` stays if anything else reads it, otherwise it
  goes too.

### Template editor

- A template's `id` is made from its label when the template is created
  (slugged, made unique) and never changes; renaming changes only the label,
  so fields that use it never break. *(My call.)*
- The field menu's visualizer picker lists the built-in visualizers, then
  the templates by label, then "Edit templates…".
- "Edit templates…" opens a dialog: the list on the left (built-ins marked
  read-only, with Duplicate), and for the selected one a label, the HTML in
  a textarea, and a live preview rendered with the value of the cell the
  menu was opened from (or a sample value). Errors (bad placeholder, `on*`
  placeholder) show under the textarea and block Save.

## Tests

- Go: `templates.toml` load/save and validation (ids, `lh-` reserved,
  placeholders); `validateField` with `template:<id>`; `DefaultVisualizer`
  for the ID paths; the one-time `raw` reset (clears only `raw` on the five
  paths, keeps other settings, runs once, a later `raw` survives);
  `/api/templates` handlers via `httptest.NewServer`, with
  `HOME` pointed at a temp dir.
- JS (`internal/web/jstest/`, `node --test`): the fill rules as pure
  functions over a minimal DOM, or the URL/placeholder logic split out so it
  needs none: encoding in path/query, whole-URL value through `safeURL`,
  `javascript:` dropped, `on*` placeholder refused, `{{` literal,
  `<script>` dropped.
- Browser check: a Timeline button on `span_id` opens the waterfall in
  place, Back returns to the table; an external link opens a new tab; a
  value of `<img src=x onerror=alert(1)>` shows as text.

## Left to the builder

- The exact look of `.lh-btn` and the editor dialog.
- Whether the parse/fill code lives in a new module or in `app.js` (a new
  module is preferred, with its pure parts testable like `columns.js`).
- CLAUDE.md notes for the new rules (template cells, `template:<id>`).
