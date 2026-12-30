import test from "node:test";
import assert from "node:assert/strict";
import { cellItems, withCellFilter } from "../static/cellmenu.js";

const f = (op, ...values) => ({ field: "status", op, values });
const pick = (op, value = "", type = "int") => ({ kind: "filter", field: "status", type, op, value });
const none = (op) => f(op);

// Each case: the filters before, the pick, the filters after.
const EDITS = [
  [[], pick("=", "500"), [f("=", "500")]],
  [[f("=", "404", "500")], pick("=", "500"), [f("=", "500")]],
  [[f("=", "404")], pick("=", "500"), [f("=", "404", "500")]],
  [[f("in", "404", "500")], pick("=", "500"), [f("=", "500")]],
  [[f("=", "404"), f("=", "500")], pick("=", "500"), [f("=", "500")]],
  [[f("!=", "500")], pick("=", "500"), [f("=", "500")]],
  [[f("!=", "404", "500")], pick("=", "500"), [f("!=", "404"), f("=", "500")]],
  [[none("empty")], pick("=", "500"), [f("=", "500")]],
  [[], pick("!=", "500"), [f("!=", "500")]],
  [[f("!=", "404")], pick("!=", "500"), [f("!=", "404", "500")]],
  [[f("!=", "500")], pick("!=", "500"), [f("!=", "500")]],
  [[f("=", "404", "500")], pick("!=", "500"), [f("=", "404")]],
  [[f("=", "500")], pick("!=", "500"), [f("!=", "500")]],
  [[f("!=", "404"), f("=", "500")], pick("!=", "500"), [f("!=", "404", "500")]],
  [[f(">=", "400")], pick(">=", "500"), [f(">=", "500")]],
  [[f(">=", "400")], pick("<=", "500"), [f(">=", "400"), f("<=", "500")]],
  [[f("contains", "a")], pick("contains", "b", "string"), [f("contains", "a"), f("contains", "b")]],
  [[f("contains", "a")], pick("contains", "a", "string"), [f("contains", "a")]],
  [[f("not-contains", "a")], pick("not-contains", "b", "string"), [f("not-contains", "a", "b")]],
  [[f("=", "500"), none("not-empty")], pick("empty"), [none("empty")]],
  [[none("empty")], pick("not-empty"), [none("not-empty")]],
  // Two rows of one operator are read as one.
  [[f("=", "404"), f("=", "500")], pick("!=", "500"), [f("=", "404")]],
  [[f("!=", "1"), f("not-in", "2")], pick("!=", "3"), [f("!=", "1", "2", "3")]],
  [[f("not-contains", "a"), f("not-contains", "b")], pick("not-contains", "c", "string"), [f("not-contains", "a", "b", "c")]],
  // Separate contains rows are never merged.
  [[f("contains", "a"), f("contains", "b")], pick("contains", "c", "string"), [f("contains", "a"), f("contains", "b"), f("contains", "c")]],
  [[f("contains", "a", "b")], pick("contains", "a", "string"), [f("contains", "a", "b"), f("contains", "a")]],
  // A boolean's = takes one value.
  [[f("=", "true")], pick("=", "false", "bool"), [f("=", "false")]],
  // Values given as numbers compare equal.
  [[f("=", 404, 500)], pick("=", "500"), [f("=", "500")]],
  [[f("!=", 500)], pick("!=", "500"), [f("!=", 500)]],
  // A duration or a float is the same value however it is written.
  [[f("=", "500ms", "1s")], pick("=", "0.5", "duration"), [f("=", "0.5")]],
  [[f("=", "1m30s", "1s")], pick("=", "90", "duration"), [f("=", "90")]],
  [[f("=", "500ms")], pick("!=", "0.5", "duration"), [f("!=", "0.5")]],
  [[f("!=", "500us")], pick("!=", "0.0005", "duration"), [f("!=", "500us")]],
  [[f("=", "1.50", "2")], pick("=", "1.5", "float"), [f("=", "1.5")]],
  [[f("=", "9007199254740993")], pick("=", "9007199254740992"), [f("=", "9007199254740993", "9007199254740992")]],
];

test("withCellFilter edits the field's rows", () => {
  for (const [before, act, after] of EDITS) {
    const copy = structuredClone(before);
    const got = withCellFilter(before, act);
    const name = JSON.stringify(before) + " " + act.op + " " + act.value;
    assert.deepEqual(got, after, name);
    assert.notEqual(got, before, name);
    assert.deepEqual(before, copy, name + ": argument changed");
  }
});

test("withCellFilter keeps places and leaves other rows alone", () => {
  const other = { field: "method", op: "=", values: ["GET"] };
  const last = { field: "path", op: "contains", values: ["/a"] };
  assert.deepEqual(withCellFilter([f("=", "404"), other], pick("=", "500")), [f("=", "404", "500"), other]);
  assert.deepEqual(withCellFilter([other, f("=", "500"), last], pick("!=", "500")), [other, f("!=", "500"), last]);
  assert.deepEqual(withCellFilter([other, last], pick(">=", "500")), [other, last, f(">=", "500")]);
  assert.deepEqual(withCellFilter([{ ...other, field: "code" }], pick("empty")), [{ ...other, field: "code" }, none("empty")]);
});

test("withCellFilter never changes a row with alternatives", () => {
  const alts = { field: "status", op: "=", values: ["200"], or: [{ field: "name", op: "=", values: ["x"] }] };
  for (const op of ["=", "!=", ">=", "contains", "not-contains"]) {
    const before = [alts];
    const copy = structuredClone(before);
    assert.deepEqual(withCellFilter(before, pick(op, "200")), [alts, f(op, "200")], op);
    assert.deepEqual(before, copy);
  }
  assert.deepEqual(withCellFilter([alts], pick("empty")), [alts, none("empty")]);
});

const ROW = { time: "2026-12-29T10:00:00Z" };
const AROUND = ["Around this time", "±1 min", { kind: "range", from: "2026-12-29T09:59:00.000Z", to: "2026-12-29T10:01:00.000Z" }];

const items = (over) => cellItems({ path: "method", type: "string", cell: { v: "GET" }, row: ROW, source: "", selection: "", traceID: "", ...over });
const brief = (over) => items(over).map((i) => [i.label, i.hint, i.act]);
const labels = (over) => items(over).map((i) => i.label);
const filter = (op, value, field = "method", type = "string") => ({ kind: "filter", field, type, op, value });

test("a string cell", () => {
  assert.deepEqual(brief({}), [
    ["Only this value", "= GET", filter("=", "GET")],
    ["Exclude this value", "!= GET", filter("!=", "GET")],
    ["Group by method", "", { kind: "group", field: "method" }],
    AROUND,
    ["Copy value", "", { kind: "copy", text: "GET" }],
  ]);
  assert.deepEqual(items({}).map((i) => i.group), ["filter", "filter", "go", "go", "copy"]);
});

test("a long value is cut in the hint only", () => {
  const long = "a\r\nb\ncdefghijklmnopqrstuvwxyz";
  const [only] = items({ cell: { v: long } });
  assert.equal(only.hint, "= a b cdefghijklmnopqrstu…");
  assert.equal(only.hint.length, "= ".length + 24);
  assert.equal(only.act.value, long);
  assert.equal(items({ cell: { v: "x".repeat(24) } })[0].hint, "= " + "x".repeat(24));
  assert.equal(items({ cell: { v: long } }).at(-1).act.text, long);
});

test("numbers can be bounded", () => {
  for (const [type, v] of [["int", 500], ["float", 1.5], ["duration", 0.0042]]) {
    const s = String(v);
    assert.deepEqual(brief({ type, cell: { v } }).slice(0, 4), [
      ["Only this value", "= " + s, filter("=", s, "method", type)],
      ["Exclude this value", "!= " + s, filter("!=", s, "method", type)],
      ["At least this value", ">= " + s, filter(">=", s, "method", type)],
      ["At most this value", "<= " + s, filter("<=", s, "method", type)],
    ], type);
  }
});

test("an integer past 2^53 offers no filter", () => {
  // The server sends it as text (exact digits, so Copy stays).
  const text = "9007199254740993";
  assert.deepEqual(brief({ type: "int", cell: { v: text } }).map((i) => i[0]), ["Group by method", "Around this time", "Copy value"]);
  assert.equal(items({ type: "int", cell: { v: text } }).at(-1).act.text, text);
  assert.deepEqual(labels({ type: "int", cell: { v: Number(text) } }), ["Group by method", "Around this time"]);
});

test("a boolean offers Only", () => {
  assert.deepEqual(labels({ type: "bool", cell: { v: true } }), ["Only this value", "Group by method", "Around this time", "Copy value"]);
  assert.equal(items({ type: "bool", cell: { v: true } })[0].act.value, "true");
});

const STAMP = "2026-12-29T10:00:00.123456789Z";

test("the record's timestamp sets the range", () => {
  const got = brief({ path: "timestamp", type: "timestamp", cell: { v: STAMP } });
  assert.deepEqual(got.slice(0, 2), [
    ["From here", "", { kind: "range", from: STAMP, to: undefined }],
    ["Until here", "", { kind: "range", from: undefined, to: STAMP }],
  ]);
  assert.deepEqual(got.slice(2).map((i) => i[0]), ["Around this time", "Copy value"]);
});

test("another timestamp filters, rounded outward to milliseconds", () => {
  const at = (v) => items({ path: "expires_at", type: "timestamp", cell: { v } });
  const ts = (op, value) => filter(op, value, "expires_at", "timestamp");
  const got = at(STAMP);
  assert.deepEqual(got.slice(0, 2).map((i) => [i.label, i.act]), [
    ["From here", ts(">=", "2026-12-29T10:00:00.123Z")],
    ["Until here", ts("<=", "2026-12-29T10:00:00.124Z")],
  ]);
  assert.deepEqual(got.slice(2).map((i) => i.label), ["Around this time", "Copy value"]);
  assert.deepEqual(at("2026-12-29T10:00:00.123000Z").slice(0, 2).map((i) => i.act.value), ["2026-12-29T10:00:00.123Z", "2026-12-29T10:00:00.123Z"]);
});

test("Around this time needs the record's time", () => {
  for (const time of ["", "nonsense", "0001-01-01T00:00:00Z", undefined]) {
    assert.ok(!labels({ row: { time } }).includes("Around this time"), String(time));
  }
});

test("a JSON value has no filter without a selection", () => {
  // The server sends JSON as text.
  const cell = { v: '{"a":1}' };
  assert.deepEqual(labels({ type: "json", cell }), ["Group by method", "Around this time", "Copy value"]);
  assert.equal(items({ type: "json", cell }).at(-1).act.text, '{"a":1}');
});

test("no value", () => {
  for (const cell of [{ v: null }, {}, undefined]) {
    assert.deepEqual(brief({ cell }).slice(0, 2), [
      ["Only empty", "", filter("empty", "")],
      ["Exclude empty", "", filter("not-empty", "")],
    ]);
    assert.ok(!labels({ cell }).includes("Copy value"));
    assert.deepEqual(labels({ path: "timestamp", type: "timestamp", cell }), ["Around this time"]);
  }
});

test("an empty string is a value without a copy", () => {
  assert.deepEqual(brief({ cell: { v: "" } }).slice(0, 2), [
    ["Only this value", "= ", filter("=", "")],
    ["Exclude this value", "!= ", filter("!=", "")],
  ]);
  assert.ok(!labels({ cell: { v: "" } }).includes("Copy value"));
});

test("a level shown from its number filters on the number", () => {
  const got = brief({ path: "severity_text", cell: { v: null }, row: { ...ROW, sev: 17 } });
  assert.deepEqual(got.slice(0, 4).map((i) => [i[0], i[2]]), [
    ["Only this value", filter("=", "17", "severity_number", "int")],
    ["Exclude this value", filter("!=", "17", "severity_number", "int")],
    ["At least this value", filter(">=", "17", "severity_number", "int")],
    ["At most this value", filter("<=", "17", "severity_number", "int")],
  ]);
  assert.deepEqual(got.slice(4).map((i) => i[0]), ["Group by severity_text", "Around this time"]);
});

test("a bad value has no filter", () => {
  assert.deepEqual(labels({ type: "int", cell: { v: "abc", bad: true }, selection: "a" }), ["Group by method", "Around this time", "Copy value"]);
});

test("selected text", () => {
  const got = brief({ cell: { v: "Timed out" }, selection: " time " });
  assert.deepEqual(got.slice(0, 2), [
    ['Contains "time"', "", filter("contains", "time")],
    ['Doesn\'t contain "time"', "", filter("not-contains", "time")],
  ]);
  assert.deepEqual(got.slice(2, 4).map((i) => i[0]), ["Only this value", "Exclude this value"]);
  const long = "abcdefghijklmnopqrstuvwxyz";
  assert.equal(items({ cell: { v: long }, selection: long })[0].label, 'Contains "abcdefghijklmnopqrstuvw…"');
  assert.equal(items({ cell: { v: long }, selection: long })[0].act.value, long);
  assert.equal(labels({ type: "json", cell: { v: '{"a":"xyz"}' }, selection: "xy" })[0], 'Contains "xy"');
  // A selection over an escape of the shown JSON isn't in the stored value.
  for (const selection of ["a\\u003cb", "u003c", "003cb", "a\\"]) {
    assert.ok(!labels({ type: "json", cell: { v: '["a\\u003cb"]' }, selection }).some((l) => /contain/i.test(l)), selection);
  }
  for (const over of [{ cell: { v: "Timed out" }, selection: "out…" }, { cell: { v: "Timed out" }, selection: "  " }, { type: "int", cell: { v: 500 }, selection: "50" }]) {
    assert.ok(!labels(over).some((l) => /contain/i.test(l)), JSON.stringify(over));
  }
});

test("Group by and Open trace", () => {
  assert.ok(!labels({ path: "log.record.original" }).some((l) => l.startsWith("Group by")));
  assert.ok(labels({ path: "log.record.original", source: "otel" }).includes("Group by log.record.original"));
  assert.deepEqual(brief({ traceID: "abc" }).slice(3, 5), [AROUND, ["Open trace", "", { kind: "trace", id: "abc" }]]);
  assert.ok(!labels({}).includes("Open trace"));
});
