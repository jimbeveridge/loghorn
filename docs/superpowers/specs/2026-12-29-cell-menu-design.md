# A right-click menu on Samples cells

- **Date:** 2026-12-29
- **Status:** Approved 2026-12-29
- **Builds on:** several values in a filter row (D-076)

## Why

Narrowing to a value seen in the grid, or hiding it, means retyping it as a filter in
the sidebar. A right-click on the cell should do it.

## The menu

On a `status_code` cell of a span:

```
status_code  500
─────────────────────────
Only this value              = 500
Exclude this value          != 500
At least this value         >= 500
At most this value          <= 500
─────────────────────────
Group by status_code
Around this time             ±1 min
Open trace
─────────────────────────
Copy value
```

| Cell | Filter items |
|---|---|
| string | Only, Exclude |
| int, float, duration | Only, Exclude, At least, At most |
| boolean | Only (the server has no `!=` for it) |
| the record's `timestamp` | From here, Until here: they set the time range |
| another timestamp field | From here (`>=`), Until here (`<=`): filters |
| JSON | none on the whole value |
| no value | Only empty, Exclude empty |
| a value that doesn't fit its column's type | none |

- **Selected text.** With text selected inside a string or JSON cell, `Contains "…"` and
  `Doesn't contain "…"` come first. They show only if the stored value holds that text.
- **A level shown from its number.** Where `severity_text` is empty and the cell shows the
  name of `severity_number`, Only, Exclude, At least and At most act on
  `severity_number`.
- **An integer past 2^53** has no filter items on its value: the page doesn't hold its
  exact digits, so the filter would match nothing.
- **Group by** opens Table grouped by the field alone. Not for `log.record.original`
  (the server refuses it) or a timestamp (nearly every value is unique).
- **Around this time** sets the range to a minute either side of the record and keeps the
  filters. Records with no time don't have it.
- **Open trace** shows if the row has a trace ID among its columns.
- **Copy value** copies the stored value whole, not the text cut to fit the cell. It isn't
  there for an empty cell.

## Rules for the filters

Rows are ANDed and a row's values are ORed, so two `=` rows on one field match nothing.
The menu therefore edits the field's row:

- **Only:** the field never gets a second `=` row. If its `=` row lists the value, the
  row narrows to it. If it doesn't, the value is added to the row. (That happens only
  when the row was edited after the records on show were read.) The value also leaves the
  field's `!=` row, and an `empty` row on the field goes.
- **Exclude:** the value is added to the field's `!=` row. If the `=` row lists it, it
  leaves that row instead; if it was the only value there, the row is replaced by `!=`.
- **At least, At most, From here, Until here:** replace the field's row with that operator.
- **Contains:** a row of its own, so that a second one narrows further. One row with both
  would match either, and widen the list.
- **Doesn't contain:** added to the field's `not-contains` row.
- **Only empty** replaces the field's `=` and `not-empty` rows. **Exclude empty** replaces
  its `empty` row.
- A row with "or" alternatives (from a favorite) is never changed.

## Behavior

- An item runs the query at once, as a click on a name in the Heatmap's grouped list does.
  Filter and search edits not applied yet are applied with it. Back undoes it.
- The menu closes on Esc, a click outside it, a scroll, or new rows. Arrow keys, Home and
  End move in it.
- Shift+right-click opens the browser's own menu.

## Out of scope

Live (its search runs in the page), the Heatmap's list, Trace and Aggregate. Sort and hide
are in the column menu.

## Approaches

- **A menu in the page that edits filter rows (chosen).** The server has every operator,
  and the result shows in the sidebar, where it can be changed.
- **More items in the column menu.** One menu, but it mixes settings of a column with
  actions on one value.
- **Icons on hover.** Easier to find, but they clutter a dense grid and leave no room for
  more than two actions.
