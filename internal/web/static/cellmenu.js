// cellmenu.js is the pure logic of the right-click menu on a Samples cell: the
// items a cell offers and what a picked filter does to the query's filters. It
// knows nothing of the DOM; its tests are in internal/web/jstest/.

import { asText, rowSeverity, toDate } from "./celltext.js";
import { canonOp, isOriginal } from "./columns.js";
import { takesMany } from "./filterrow.js";

const HINT_LEN = 24;
const AROUND_MS = 60_000;
const NUMBERS = new Set(["int", "float", "duration"]);

// cut is a value on one line, short enough for the menu.
function cut(s) {
  const chars = Array.from(s.replace(/\r\n|\r|\n/g, " "));
  return chars.length > HINT_LEN ? chars.slice(0, HINT_LEN - 1).join("") + "…" : chars.join("");
}

const item = (group, label, hint, act) => ({ group, label, hint, act });

// filterItem is an item that edits the filters of field.
function filterItem(label, field, type, op, value = "", hint = value === "" && op.endsWith("empty") ? "" : op + " " + cut(value)) {
  return item("filter", label, hint, { kind: "filter", field, type, op, value });
}

// valueItems are Only and Exclude, and the bounds where the type has an order.
function valueItems(field, type, value) {
  const out = [filterItem("Only this value", field, type, "=", value)];
  if (type === "bool") return out; // no != on a boolean
  out.push(filterItem("Exclude this value", field, type, "!=", value));
  if (NUMBERS.has(type)) {
    out.push(filterItem("At least this value", field, type, ">=", value), filterItem("At most this value", field, type, "<=", value));
  }
  return out;
}

// timeItems are From here and Until here. The record's own timestamp sets the
// time range; another field's become filters, which hold milliseconds, so the
// ends round outward to keep the record in.
function timeItems(path, v) {
  const d = toDate(v);
  if (!d || isNaN(d.getTime())) return [];
  if (path === "timestamp") {
    const from = String(v);
    return [
      item("filter", "From here", "", { kind: "range", from, to: undefined }),
      item("filter", "Until here", "", { kind: "range", from: undefined, to: from }),
    ];
  }
  const finer = /\.\d{3}\d*[1-9]/.test(String(v));
  const up = new Date(d.getTime() + (finer ? 1 : 0));
  return [
    filterItem("From here", path, "timestamp", ">=", d.toISOString()),
    filterItem("Until here", path, "timestamp", "<=", up.toISOString()),
  ];
}

function filterItems({ path, type, cell, row, selection }, v, unsafe) {
  if (cell && cell.bad) return [];
  if (v === null || v === undefined) {
    const sev = rowSeverity({ path }, row);
    if (sev) return valueItems("severity_number", "int", String(sev));
    if (path === "timestamp") return [];
    return [filterItem("Only empty", path, type, "empty"), filterItem("Exclude empty", path, type, "not-empty")];
  }
  if (unsafe) return []; // the page lost digits: a filter would match nothing
  if (type === "timestamp") return timeItems(path, v);
  if (type === "bool" || NUMBERS.has(type)) return valueItems(path, type, String(v));
  const out = [];
  const sel = (selection || "").trim();
  if (sel && (type === "string" || type === "json") && asText(v).toLowerCase().includes(sel.toLowerCase())) {
    const q = '"' + cut(sel) + '"';
    out.push(filterItem("Contains " + q, path, type, "contains", sel, ""), filterItem("Doesn't contain " + q, path, type, "not-contains", sel, ""));
  }
  if (type === "string") out.push(...valueItems(path, type, asText(v)));
  return out;
}

// cellItems lists what the menu offers on the cell ({v, bad}, or none) of
// column path of the schema type, in row. selection is the text selected in
// the cell, and traceID the row's trace; "" for none.
export function cellItems({ path, type, cell, row, source, selection, traceID }) {
  const v = cell ? cell.v : undefined;
  const unsafe = type === "int" && typeof v === "number" && !Number.isSafeInteger(v);
  const out = filterItems({ path, type, cell, row, selection }, v, unsafe);

  if (path !== "timestamp" && type !== "timestamp" && !isOriginal(source, path)) {
    out.push(item("go", "Group by " + path, "", { kind: "group", field: path }));
  }
  const t = Date.parse(row.time);
  if (!isNaN(t) && !row.time.startsWith("0001-")) {
    const at = (ms) => new Date(t + ms).toISOString();
    out.push(item("go", "Around this time", "±1 min", { kind: "range", from: at(-AROUND_MS), to: at(AROUND_MS) }));
  }
  if (traceID) out.push(item("go", "Open trace", "", { kind: "trace", id: traceID }));

  const text = asText(v);
  if (text !== "" && !unsafe) out.push(item("copy", "Copy value", "", { kind: "copy", text }));
  return out;
}

// withCellFilter is filters after the pick act: a new array. Filters are ANDed
// and a row's values ORed, so a second = row on a field would match nothing:
// the pick edits the field's rows instead. A row with "or" alternatives is
// never changed.
export function withCellFilter(filters, { field, type, op, value }) {
  let out = filters.slice();
  const is = (f, ...ops) => f.field === field && !(f.or && f.or.length) && ops.includes(canonOp(f.op));
  const same = (a) => String(a) === String(value);
  // held is the values of the rows of o, read as one row.
  const held = (o) => [...new Set(out.filter((f) => is(f, o)).flatMap((f) => f.values || []))];
  // put replaces the rows of ops with one row, in the first one's place; with
  // none, the row goes last.
  const put = (ops, o, values) => {
    const at = out.findIndex((f) => is(f, ...ops));
    out = out.filter((f) => !is(f, ...ops));
    out.splice(at < 0 ? out.length : at, 0, { field, op: o, values });
  };
  const add = (o, values) => (takesMany(type, o) ? [...values, value] : [value]);

  switch (op) {
    case "=": {
      const eq = held("=");
      put(["="], "=", eq.some(same) ? [value] : add("=", eq));
      // The value leaves the != row, and an empty row goes.
      out = out.flatMap((f) => {
        if (is(f, "empty")) return [];
        if (!is(f, "!=") || !(f.values || []).some(same)) return [f];
        const values = f.values.filter((a) => !same(a));
        return values.length ? [{ field, op: "!=", values }] : [];
      });
      break;
    }
    case "!=": {
      const eq = held("=");
      const ne = held("!=");
      if (eq.some(same)) {
        const rest = eq.filter((a) => !same(a));
        if (rest.length) {
          put(["="], "=", rest);
          break;
        }
        // The = row held nothing else: a != row takes its place, or the
        // field's own one takes the value.
        if (out.some((f) => is(f, "!="))) out = out.filter((f) => !is(f, "="));
        else {
          put(["="], "!=", [value]);
          break;
        }
      }
      if (!ne.some(same)) put(["!="], "!=", add("!=", ne));
      break;
    }
    case "contains":
      // A row of its own, so that a second one narrows further.
      if (!out.some((f) => is(f, op) && f.values?.length === 1 && same(f.values[0]))) out.push({ field, op, values: [value] });
      break;
    case "not-contains": {
      const not = held(op);
      if (!not.some(same)) put([op], op, add(op, not));
      break;
    }
    case "empty":
      put(["=", "not-empty", "empty"], op, []);
      break;
    case "not-empty":
      put(["empty", "not-empty"], op, []);
      break;
    default:
      put([op], op, [value]);
  }
  return out;
}
