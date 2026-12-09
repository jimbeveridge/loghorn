// loghorn environments: the pure logic of the header's environment box (no
// DOM, no localStorage). An environment is a record's env_key, "<where>/<what>"
// (dev/app, dev/test); All environments (ALL_ENVS) is no env condition.

export const ALL_ENVS = "*";
export const DEV_APP = "dev/app";
export const DEV_TEST = "dev/test";
// ENV_FILTER_MIN is the list length from which the box shows its filter.
export const ENV_FILTER_MIN = 6;

// lastMs is a facet value's or pair's last activity in ms, 0 when unknown.
export const lastMs = (v) => {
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
// release and dropped: run and at (runs are gone), tests (envFromParams
// reads it as dev/test first), and host and commit (the focus is env, repo
// and branch now).
const LEGACY_KEYS = ["run", "at", "tests", "host", "commit"];

// dropLegacyFocus deletes the legacy focus keys from p (URL parameters or a
// remembered focus) and reports whether it deleted any. service goes too
// when app is present; alone it is the page's alias of app and stays. Call
// it after envFromParams, which reads tests.
export function dropLegacyFocus(p) {
  let dropped = false;
  const keys = p.has("app") ? LEGACY_KEYS.concat("service") : LEGACY_KEYS;
  for (const k of keys) {
    if (!p.has(k)) continue;
    p.delete(k);
    dropped = true;
  }
  return dropped;
}

// ---- the worktree box ----

// FOCUS_FACETS are the facets a focus constrains, in the order the URL
// writes them: the environment, then the worktree (repo and branch).
export const FOCUS_FACETS = ["env", "repo", "branch"];

const val = (v) => (v === undefined ? null : v);
const hasKey = (o, k) => !!o && Object.prototype.hasOwnProperty.call(o, k);

// isWorktree reports whether a pair's values name a worktree: a repo or a
// branch. Records with neither are no worktree and are never listed.
export function isWorktree(values) {
  return !!values && (val(values.repo) !== null || val(values.branch) !== null);
}

// sameWorktree reports whether focus f names exactly values' repo and
// branch (NULL equal to NULL).
function sameWorktree(f, values) {
  return hasKey(f, "repo") && hasKey(f, "branch") && f.repo === val(values.repo) && f.branch === val(values.branch);
}

// nextFocus is the focus after a pick in the ordered group (environment,
// then worktree). part is "env" (value: an env, or ALL_ENVS) or "worktree"
// (value: a pair's values {repo, branch}, or null for All worktrees).
// worktrees are the new env's listed pairs ({values}). All environments
// clears the worktree; a new env keeps it only when worktrees list it; a
// worktree sets both repo and branch, a missing one as NULL.
export function nextFocus(focus, part, value, worktrees) {
  const f = focus || {};
  const out = {};
  if (part === "env") {
    out.env = value;
    if (value === ALL_ENVS) return out;
    if ((hasKey(f, "repo") || hasKey(f, "branch")) && (worktrees || []).some((p) => p && sameWorktree(f, p.values || {}))) {
      out.repo = f.repo;
      out.branch = f.branch;
    }
    return out;
  }
  if (hasKey(f, "env")) out.env = f.env;
  if (value) {
    out.repo = val(value.repo);
    out.branch = val(value.branch);
  }
  return out;
}

// repoName is a repo URL's last path element without .git.
export function repoName(repo) {
  if (repo === null || repo === undefined) return "(no repo)";
  const parts = String(repo).replace(/\/+$/, "").replace(/\.git$/, "").split(/[/:]/);
  return parts[parts.length - 1] || String(repo);
}

// worktreeLabels labels each of pairs (worktrees only: see isWorktree): its
// branch, or "(no branch)"; where two listed pairs share a branch, " · " and
// the repo's name follow.
export function worktreeLabels(pairs) {
  const branch = (p) => val(p.values.branch);
  const n = new Map();
  for (const p of pairs) n.set(branch(p), (n.get(branch(p)) || 0) + 1);
  return pairs.map((p) => {
    const b = branch(p);
    const s = b === null ? "(no branch)" : String(b);
    return n.get(b) > 1 ? s + " · " + repoName(p.values.repo) : s;
  });
}
