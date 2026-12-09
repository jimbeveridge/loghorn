// loghorn environments: the pure logic of the header's environment box (no
// DOM, no localStorage). An environment is a record's env_key, "<where>/<what>"
// (dev/app, dev/test); All environments (ALL_ENVS) is no env condition.

export const ALL_ENVS = "*";
export const DEV_APP = "dev/app";
export const DEV_TEST = "dev/test";
// ENV_FILTER_MIN is the list length from which the box shows its filter.
export const ENV_FILTER_MIN = 6;

const lastMs = (v) => {
  const t = Date.parse(v && v.last);
  return isNaN(t) ? 0 : t;
};

// envList is the env strings of facet values (/api/focus/facets' env list),
// newest last first, ties by text; null and empty values are dropped.
export function envList(values) {
  const vs = (Array.isArray(values) ? values : []).filter((v) => v && typeof v.value === "string" && v.value !== "");
  vs.sort((a, b) => lastMs(b) - lastMs(a) || (a.value < b.value ? -1 : a.value > b.value ? 1 : 0));
  return vs.map((v) => v.value);
}

// filterEnvs keeps the envs of list containing text, case ignored; "" keeps all.
export function filterEnvs(list, text) {
  const t = String(text || "").toLowerCase();
  return t ? list.filter((e) => e.toLowerCase().includes(t)) : list.slice();
}

// defaultEnv is the env a focus gets when none is chosen: dev/app when the
// app has it, else its newest, else "" (the app has none yet).
export function defaultEnv(list) {
  if (list.includes(DEV_APP)) return DEV_APP;
  return list.length ? list[0] : "";
}

// pickEnv is the env the page uses: current when it is All or one of list's,
// else the default (an old or retired value never lands on an empty view).
export function pickEnv(current, list) {
  if (current === ALL_ENVS || (current && list.includes(current))) return current;
  return defaultEnv(list);
}

// envFromParams reads the env of URL parameters: env= when set, else
// dev/test for the old tests=only, else null (not chosen).
export function envFromParams(p) {
  const v = p.get("env");
  if (v !== null && v !== "") return v;
  if (p.get("tests") === "only") return DEV_TEST;
  return null;
}

// LEGACY_KEYS are the focus parameters an older page wrote, read for one
// release and dropped: run and at (runs are gone) and tests (envFromParams
// reads it as dev/test first).
const LEGACY_KEYS = ["run", "at", "tests"];

// dropLegacyFocus deletes the legacy focus keys from p (URL parameters or a
// remembered focus) and reports whether it deleted any. Call it after
// envFromParams, which reads tests.
export function dropLegacyFocus(p) {
  let dropped = false;
  for (const k of LEGACY_KEYS) {
    if (!p.has(k)) continue;
    p.delete(k);
    dropped = true;
  }
  return dropped;
}
