// loghorn page focus: the workspaces and run of one app the page looks at.
// The focus is not part of the query (q): it lives in the URL as the
// parameters host, repo, branch, env, service, commit, run, tests and at
// (an empty value is NULL), is remembered per app in localStorage, and every request
// that selects records sends it (focusJSON). With no focus the page sends
// none and the server applies its default, the most recently active
// workspace, all runs; the page adopts that one as soon as the workspaces
// load. The rows are the header's path: app › workspace › run.
// Every value reaches the DOM through textContent or attributes.

const $ = (id) => document.getElementById(id);
const enc = encodeURIComponent;

const ALL_APPS = "*";
const FACETS = ["host", "repo", "branch", "env", "service", "commit"];
const WORKSPACE = ["host", "repo", "branch"];
const KEY = "loghorn.focus."; // localStorage: loghorn.focus.<app> = the focus's URL parameters
const ALL_WORKSPACES = "all"; // the select's value for All workspaces
const CURRENT = "current"; // the select's value for a focus no listed workspace matches

// focus is the page's focus: constraints maps a facet to a string, or null
// for NULL; a facet absent from it is unconstrained. run is "all" (the
// default), "this" or a run key; tests is the scope, "" (the app's own
// records) or "only" (only test instances'); at is an RFC 3339 time or ""
// (now).
export const focus = { constraints: {}, run: "all", tests: "", at: "" };
const TESTS_ONLY = "only";

let present = false; // the page has a focus; without one, none is sent
let owner = null; // the app the focus belongs to; null before the first app
let latest = 0; // the newest loadWorkspaces call; an older answer is dropped
let shown = []; // the workspaces the row lists, latest activity first
let latestRuns = 0; // the newest loadRuns call; an older answer is dropped
let lanes = []; // the lanes the Run row lists
let thisSince = ""; // This run's start as the last result gave it ("HH:MM"), or ""
let d = null; // deps from initFocus

// remembers reports whether app has a focus of its own: one app, not All.
const remembers = (app) => !!app && app !== ALL_APPS;

const has = (o, k) => Object.prototype.hasOwnProperty.call(o, k);

// hasFocus reports whether the page has a focus (else the server's default
// applies).
export function hasFocus() {
  return present;
}

function setFocus(f) {
  present = !!f;
  focus.constraints = f ? Object.assign({}, f.constraints) : {};
  focus.run = f && f.run ? f.run : "all";
  focus.tests = f && f.tests === TESTS_ONLY ? TESTS_ONLY : "";
  focus.at = f && f.at ? f.at : "";
}

// focusFromParams reads a focus from URL parameters; null when they hold
// none (no run=: the page always writes run).
export function focusFromParams(p) {
  if (!p.has("run")) return null;
  const constraints = {};
  for (const fc of FACETS) {
    if (!p.has(fc)) continue;
    const v = p.get(fc);
    constraints[fc] = v === "" ? null : v;
  }
  return { constraints, run: p.get("run") || "all", tests: p.get("tests") === TESTS_ONLY ? TESTS_ONLY : "", at: p.get("at") || "" };
}

// focusParams is the focus as URL parameters, "&host=…&repo=…&branch=…
// &run=…": facets in a fixed order, NULL as an empty value, run always,
// tests when set; "" with no focus.
export function focusParams() {
  if (!present) return "";
  let s = "";
  for (const fc of FACETS) {
    if (!has(focus.constraints, fc)) continue;
    const v = focus.constraints[fc];
    s += "&" + fc + "=" + (v === null ? "" : enc(v));
  }
  s += "&run=" + enc(focus.run || "all");
  if (focus.tests) s += "&tests=" + enc(focus.tests);
  if (focus.at) s += "&at=" + enc(focus.at);
  return s;
}

// focusJSON is the focus as the server reads it (q.focus, ?focus=); null
// with no focus, so the request carries none and the server's default
// applies.
export function focusJSON() {
  if (!present) return null;
  const o = {};
  for (const fc of FACETS) if (has(focus.constraints, fc)) o[fc] = focus.constraints[fc];
  o.run = focus.run || "all";
  if (focus.tests) o.tests = focus.tests;
  if (focus.at) o.at = focus.at;
  return o;
}

// rememberFocus stores the focus as app's, for the next visit. Never for
// All apps.
export function rememberFocus(app) {
  if (!remembers(app) || !present) return;
  try {
    localStorage.setItem(KEY + app, focusParams().slice(1));
  } catch {
    // the remembered focus is a per-browser convenience only
  }
}

// migrateRemembered runs once per browser, before any focus is recalled:
// before the All runs default the page remembered run=this for every app it
// visited, so those entries become run=all. The marker keeps it from running
// again, so a This run picked afterwards stays. Entries that don't parse are
// left alone. A later migration of remembered focus needs a new marker
// value, or browsers that ran this one skip it.
const MIGRATED = "loghorn.focus.migrated";
function migrateRemembered() {
  try {
    if (localStorage.getItem(MIGRATED) !== null) return;
    const keys = [];
    for (let i = 0; i < localStorage.length; i++) keys.push(localStorage.key(i));
    for (const k of keys) {
      if (!k.startsWith(KEY) || k === MIGRATED) continue;
      const p = new URLSearchParams(localStorage.getItem(k) || "");
      if (p.get("run") !== "this") continue;
      p.set("run", "all");
      localStorage.setItem(k, p.toString());
    }
    localStorage.setItem(MIGRATED, "all-runs-1");
  } catch {
    // the remembered focus is a per-browser convenience only
  }
}
migrateRemembered();

// recalledFocus is app's remembered focus, or null.
export function recalledFocus(app) {
  if (!remembers(app)) return null;
  try {
    const s = localStorage.getItem(KEY + app);
    return s ? focusFromParams(new URLSearchParams(s)) : null;
  } catch {
    return null;
  }
}

// useFocusFor gives the focus to app, unless it is app's already: under All
// apps none; else fromURL (which becomes app's remembered focus), else the
// remembered one, else none, so the server's default applies until the
// workspaces load. It reports whether the focus changed hands.
export function useFocusFor(app, fromURL) {
  if (owner === app) return false;
  owner = app;
  shown = [];
  lanes = [];
  if (!remembers(app)) {
    setFocus(null);
    return true;
  }
  if (fromURL) {
    setFocus(fromURL);
    rememberFocus(app);
    return true;
  }
  setFocus(recalledFocus(app));
  return true;
}

// otherConstraints are the focus's constraints besides the workspace's,
// and its tests scope.
function otherConstraints() {
  const o = {};
  for (const fc of FACETS) if (!WORKSPACE.includes(fc) && has(focus.constraints, fc)) o[fc] = focus.constraints[fc];
  if (present && focus.tests) o.tests = focus.tests;
  return o;
}

const lastMs = (p) => {
  const t = Date.parse(p.last);
  return isNaN(t) ? 0 : t;
};

// loadWorkspaces fetches app's workspaces (host × repo × branch pairs
// among the records the focus's other constraints keep), latest activity
// first. mine is the caller's sequence number; the answer is null when a
// newer call superseded this one. Under All apps there are none. A failed
// fetch lists none, so the rest of the page still loads.
export async function loadWorkspaces(app, mine) {
  latest = mine;
  if (!remembers(app)) return [];
  let path = "/api/focus/facets?pairs=" + WORKSPACE.join(",") + "&app=" + enc(app);
  const others = otherConstraints();
  if (Object.keys(others).length) path += "&focus=" + enc(JSON.stringify(Object.assign(others, { run: "all" })));
  let data = null;
  try {
    data = await d.api("GET", path);
  } catch {
    data = null;
  }
  if (mine !== latest) return null;
  const pairs = data && Array.isArray(data.pairs) ? data.pairs.filter((p) => p && p.values) : [];
  return pairs.sort((a, b) => lastMs(b) - lastMs(a));
}

// adoptDefault makes the server's default the page's focus when app has
// none yet: the most recently active of pairs (loadWorkspaces' order), all
// runs. It reports whether it did; the caller writes the URL.
export function adoptDefault(app, pairs) {
  if (present || !remembers(app) || app !== owner || !pairs || !pairs.length) return false;
  const constraints = {};
  for (const fc of WORKSPACE) constraints[fc] = pairs[0].values[fc] ?? null;
  setFocus({ constraints, run: "all", tests: focus.tests, at: "" });
  rememberFocus(app);
  return true;
}

// repoName is a repo URL's last path element without .git.
export function repoName(repo) {
  if (repo === null || repo === undefined) return "(no repo)";
  const parts = String(repo).replace(/\/+$/, "").replace(/\.git$/, "").split(/[/:]/);
  return parts[parts.length - 1] || String(repo);
}

// wsLabel is a workspace's label: "<branch> @ <host>", or "<host> (no
// branch)"; with dup (another listed workspace shares branch and host) the
// repo's name follows: "main @ laptop · shop".
function wsLabel(v, dup) {
  const host = v.host ?? "(no host)";
  let s = v.branch === null || v.branch === undefined ? host + " (no branch)" : v.branch + " @ " + host;
  if (dup) s += " · " + repoName(v.repo);
  return s;
}

const branchHost = (v) => JSON.stringify([v.branch ?? null, v.host ?? null]);

// wsLabels labels each of pairs, adding the repo where branch and host
// repeat.
function wsLabels(pairs) {
  const n = new Map();
  for (const p of pairs) n.set(branchHost(p.values), (n.get(branchHost(p.values)) || 0) + 1);
  return pairs.map((p) => wsLabel(p.values, n.get(branchHost(p.values)) > 1));
}

// sameWorkspace reports whether the focus constrains exactly v's host,
// repo and branch.
function sameWorkspace(v) {
  return WORKSPACE.every((fc) => has(focus.constraints, fc) && focus.constraints[fc] === (v[fc] ?? null));
}

// fits reports whether workspace v has every workspace value the focus
// constrains; a facet the focus leaves unconstrained (a detached commit's
// branch, a repo-less checkout's repo) takes any value.
function fits(v) {
  return WORKSPACE.every((fc) => !has(focus.constraints, fc) || focus.constraints[fc] === (v[fc] ?? null));
}

// selected is the select value the focus shows: a listed workspace's index
// (the one it names, or the only one it fits), ALL_WORKSPACES, or CURRENT
// for a focus no single listed workspace stands for.
function selected(pairs) {
  if (!present || WORKSPACE.every((fc) => !has(focus.constraints, fc))) return ALL_WORKSPACES;
  let i = pairs.findIndex((p) => sameWorkspace(p.values));
  if (i < 0 && !WORKSPACE.every((fc) => has(focus.constraints, fc))) {
    const fit = pairs.map((p, j) => (fits(p.values) ? j : -1)).filter((j) => j >= 0);
    if (fit.length === 1) i = fit[0];
  }
  return i >= 0 ? String(i) : CURRENT;
}

// currentText labels a focus no single listed workspace stands for: its
// workspace values, "any host" / "any branch" for one it leaves
// unconstrained, and "(nothing yet)" when no listed workspace fits it.
function currentText(pairs) {
  const c = focus.constraints;
  const host = has(c, "host") ? c.host ?? "(no host)" : "any host";
  let s;
  if (!has(c, "branch")) s = "any branch @ " + host;
  else if (c.branch === null) s = host + " (no branch)";
  else s = c.branch + " @ " + host;
  return pairs.some((p) => fits(p.values)) ? s : s + " (nothing yet)";
}

function option(text, value, title) {
  const o = document.createElement("option");
  o.textContent = text;
  o.value = value;
  if (title) o.title = title;
  return o;
}

// renderWorkspaces draws the Workspace row: app's workspaces, latest
// activity first, then All workspaces, and beside them how many others are
// active. Under All apps the row is disabled and shows "—".
export function renderWorkspaces(app, pairs) {
  const sel = $("workspace");
  const note = $("workspace-others");
  sel.replaceChildren();
  if (!remembers(app)) {
    shown = [];
    sel.append(option("—", ""));
    sel.disabled = true;
    sel.title = "Choose an app to pick a workspace";
    sel.style.width = "";
    note.hidden = true;
    syncBranchBanner(app);
    return;
  }
  shown = pairs || [];
  sel.disabled = false;
  sel.removeAttribute("title");
  const labels = wsLabels(shown);
  shown.forEach((p, i) => sel.append(option(labels[i], String(i), p.values.repo ?? "no repo")));
  const cur = selected(shown);
  if (cur === CURRENT) {
    const repo = has(focus.constraints, "repo") ? focus.constraints.repo ?? "no repo" : "any repo";
    sel.prepend(option(currentText(shown), CURRENT, repo));
  }
  const all = option("All workspaces", ALL_WORKSPACES);
  if (cur === ALL_WORKSPACES && shown.length) {
    // The row shows what the view looks at: every listed workspace.
    all.textContent = shown.length === 1 ? labels[0] : manyText(shown);
    all.title = "All workspaces";
  }
  sel.append(all);
  sel.value = cur;
  const others = shown.filter((p, i) => p.active && String(i) !== cur && !(cur === CURRENT && fits(p.values))).length;
  note.hidden = cur === ALL_WORKSPACES || others === 0;
  note.textContent = others + (others === 1 ? " other active" : " others active");
  fullTitle(sel);
  syncBranchBanner(app);
}

const plural = (n, one, many) => n + " " + (n === 1 ? one : many);

// manyText is the Workspace row's text under All workspaces with several
// workspaces: "<Many> · 3 worktrees, 2 hosts".
function manyText(pairs) {
  const hosts = new Set(pairs.map((p) => p.values.host ?? null));
  return "<Many> · " + plural(pairs.length, "worktree", "worktrees") + ", " + plural(hosts.size, "host", "hosts");
}

// noBranch reports whether the focus picks a workspace whose app sends no
// branch (a NULL branch constraint).
function noBranch() {
  return present && has(focus.constraints, "branch") && focus.constraints.branch === null;
}

// syncBranchBanner shows the no-branch note above the results while the
// focus is a "(no branch)" workspace of app. It is not the error banner, so
// clearError leaves it.
function syncBranchBanner(app) {
  $("focus-banner").hidden = !(remembers(app) && noBranch());
}

// emptyText is the empty result's note when the focus matches nothing yet:
// "Nothing from <branch> on <host> yet", or "Nothing from <host> (no
// branch) yet".
export function emptyText() {
  const c = present ? focus.constraints : {};
  const host = has(c, "host") ? c.host ?? "(no host)" : "";
  if (has(c, "branch") && c.branch === null) return "Nothing from " + (host || "here") + " (no branch) yet";
  if (has(c, "branch")) return "Nothing from " + c.branch + (host ? " on " + host : "") + " yet";
  if (has(c, "commit")) return "Nothing from commit " + short(c.commit) + (host ? " on " + host : "") + " yet";
  return host ? "Nothing from " + host + " yet" : "Nothing in this focus yet";
}

const short = (sha) => (sha === null || sha === undefined ? "(no commit)" : String(sha).slice(0, 7));

const pad = (n) => String(n).padStart(2, "0");

// shortLocal is a time as local "HH:MM" today, else "YYYY-MM-DD HH:MM".
export function shortLocal(iso) {
  const d = new Date(iso);
  if (isNaN(d.getTime())) return "";
  const t = pad(d.getHours()) + ":" + pad(d.getMinutes());
  const now = new Date();
  if (d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()) return t;
  return d.getFullYear() + "-" + pad(d.getMonth() + 1) + "-" + pad(d.getDate()) + " " + t;
}

// ---- the Run row ----

const RUN_PREFIX = "run:"; // the Run select's value for a run: run:<key>
const COMMIT_PREFIX = "commit:"; // and for a commit: commit:<sha>

// loadRuns fetches app's lanes and their runs in the focus's constraints
// but its commit (the Run row's own), so every run and commit stays
// listed. mine is the caller's sequence number; the answer is null when a
// newer call superseded this one. Under All apps there are none; a failed
// fetch lists none.
export async function loadRuns(app, mine) {
  latestRuns = mine;
  if (!remembers(app)) return [];
  let path = "/api/focus/runs?app=" + enc(app);
  if (present) {
    const o = {};
    for (const fc of FACETS) if (fc !== "commit" && has(focus.constraints, fc)) o[fc] = focus.constraints[fc];
    o.run = "all";
    if (focus.tests) o.tests = focus.tests;
    path += "&focus=" + enc(JSON.stringify(o));
  }
  let data = null;
  try {
    data = await d.api("GET", path);
  } catch {
    data = null;
  }
  if (mine !== latestRuns) return null;
  return data && Array.isArray(data.lanes) ? data.lanes.filter((l) => l && Array.isArray(l.runs)) : [];
}

// laneText names a lane by its service and env: "shop-api · dev".
function laneText(l) {
  const f = l.facets || {};
  let s = f.service ?? "(no service)";
  if (f.env !== null && f.env !== undefined) s += " · " + f.env;
  return s;
}

// runText is a run's option: "<service> · <env> — <start> · <commit 7> ·
// <n> records".
function runText(l, r) {
  return laneText(l) + " — " + shortLocal(r.first) + " · " + short(r.commit) + " · " + plural(r.n || 0, "record", "records");
}

// laneCommits is the distinct commits of lanes' runs, the latest run's first.
function laneCommits(ls) {
  const runs = [];
  for (const l of ls) for (const r of l.runs) if (r.commit !== null && r.commit !== undefined) runs.push(r);
  runs.sort((a, b) => lastMs(b) - lastMs(a));
  return [...new Set(runs.map((r) => r.commit))];
}

// runSelected is the Run select's value for the focus.
function runSelected() {
  const run = present ? focus.run || "all" : "all";
  if (present && has(focus.constraints, "commit") && run === "all") return COMMIT_PREFIX + focus.constraints.commit;
  if (run === "this" || run === "all") return run;
  return RUN_PREFIX + run;
}

const RECENT_RUNS = 5; // the newest runs the Run select lists
const RECENT_COMMITS = 3; // and the newest commits
const PREV = "prev"; // the Run select's Previous run
const BROWSE = "browse"; // and Browse runs…

const firstMs = (p) => {
  const t = Date.parse(p.first);
  return isNaN(t) ? 0 : t;
};

// flatRuns is every run of ls's lanes with its lane, [{l, r}].
function flatRuns(ls) {
  const all = [];
  for (const l of ls) for (const r of l.runs) all.push({ l, r });
  return all;
}

// previousRun is the newest run (by first, then key) that started before
// This run's earliest first, across lanes, or null when there is none or
// This run lists no run.
function previousRun(all) {
  const mine = all.filter((x) => x.r.this).map((x) => firstMs(x.r));
  if (!mine.length) return null;
  const before = Math.min(...mine);
  let best = null;
  for (const x of all) {
    if (x.r.this || firstMs(x.r) >= before) continue;
    if (!best || firstMs(x.r) > firstMs(best.r) || (firstMs(x.r) === firstMs(best.r) && String(x.r.key) > String(best.r.key))) best = x;
  }
  return best;
}

// renderRuns draws the run segment: This run (with its start once a result
// gave it); Previous run; the newest few runs (neither under All
// workspaces); the newest commits; all runs; Browse runs…. Under All apps
// it is disabled. The segment is muted on all runs, and otherwise shows ✕
// to go back to all runs. Some options sit inside optgroups, so insert a
// top-level option before sel.children[i], never before sel.options[i].
export function renderRuns(app, ls) {
  renderScope(app);
  const sel = $("run");
  sel.replaceChildren();
  if (!remembers(app)) {
    lanes = [];
    sel.append(option("—", ""));
    sel.disabled = true;
    sel.title = "Choose an app to pick a run";
    sel.style.width = "";
    syncRunSeg("");
    return;
  }
  lanes = ls || [];
  sel.disabled = false;
  sel.removeAttribute("title");
  sel.append(option(thisText(), "this", "the latest run of each lane, resolved at every refresh"));
  const allWs = !present || WORKSPACE.every((fc) => !has(focus.constraints, fc));
  if (!allWs) {
    const all = flatRuns(lanes);
    const prev = previousRun(all);
    if (prev) sel.append(option("Previous run — " + runText(prev.l, prev.r), PREV, "the run before This run"));
    all.sort((a, b) => lastMs(b.r) - lastMs(a.r));
    for (const { l, r } of all.slice(0, RECENT_RUNS)) sel.append(option(runText(l, r), RUN_PREFIX + r.key, r.this ? "in This run" : ""));
  }
  for (const c of laneCommits(lanes).slice(0, RECENT_COMMITS)) sel.append(option("Commit " + short(c), COMMIT_PREFIX + c, c));
  sel.append(option("all runs", "all", "every run of the workspace; the time range narrows them"));
  sel.append(option("Browse runs…", BROWSE, "list every run in the Runs view"));
  const cur = runSelected();
  if (![...sel.options].some((o) => o.value === cur)) {
    // a run or commit the list lacks (an older run picked in Runs mode, an
    // old link): a run of the lanes as its option reads, else as it is
    const key = cur.slice(RUN_PREFIX.length);
    const known = cur.startsWith(RUN_PREFIX) ? flatRuns(lanes).find(({ r }) => String(r.key) === key) : null;
    const text = cur.startsWith(COMMIT_PREFIX) ? "Commit " + short(cur.slice(COMMIT_PREFIX.length)) : known ? runText(known.l, known.r) : "Run " + key;
    sel.insertBefore(option(text, cur), sel.children[1] || null); // after This run
  }
  sel.value = cur;
  syncRunSeg(cur);
}

const thisText = () => (thisSince ? "This run · since " + thisSince : "This run");

// syncRunSeg mutes the run segment on all runs (or with no app) and shows
// its ✕ for any other pick; cur is the select's value ("" when disabled).
function syncRunSeg(cur) {
  const picked = !!cur && cur !== "all";
  $("ctx-run").classList.toggle("ctx-muted", !picked);
  $("run-clear").hidden = !picked;
  if (cur) fullTitle($("run"));
}

// fullTitle puts the selected option's full text in sel's title, since the
// header truncates long labels, and sizes sel to that text (a select is
// otherwise as wide as its longest option); CSS max-width caps it.
export function fullTitle(sel) {
  const o = sel.selectedOptions[0];
  if (!o) return;
  sel.title = o.title && o.title !== o.textContent ? o.textContent + " — " + o.title : o.textContent;
  const ctx = (measure ||= document.createElement("canvas").getContext("2d"));
  if (!ctx) return;
  const cs = getComputedStyle(sel);
  ctx.font = cs.fontWeight + " " + cs.fontSize + " " + cs.fontFamily;
  sel.style.width = Math.ceil(ctx.measureText(o.textContent).width) + 30 + "px"; // padding and the arrow
}

let measure = null; // fullTitle's canvas context

// noteSince names This run's start ("HH:MM", or "" for none) in its option,
// as the last result gave it.
export function noteSince(since) {
  if (since === thisSince) return;
  thisSince = since;
  const o = [...$("run").options].find((x) => x.value === "this");
  if (!o) return;
  o.textContent = thisText();
  if (o.selected) fullTitle($("run"));
}

// pickRun applies the Run select's choice: This run, a run, a commit
// (commit=<sha>, run=all) or All runs. Anything but a commit clears the
// commit constraint.
function pickRun() {
  const v = $("run").value;
  if (!remembers(owner) || !v) return;
  if (v === BROWSE) {
    renderRuns(owner, lanes); // put the select back on the focus's value
    if (d.onBrowse) d.onBrowse();
    return;
  }
  let key = "";
  if (v === PREV) {
    const prev = previousRun(flatRuns(lanes));
    if (!prev) return;
    key = String(prev.r.key);
  }
  const constraints = present ? Object.assign({}, focus.constraints) : defaultConstraints();
  delete constraints.commit;
  let run = v;
  if (key) {
    run = key; // a run, not a new kind of focus
  } else if (v.startsWith(COMMIT_PREFIX)) {
    constraints.commit = v.slice(COMMIT_PREFIX.length);
    run = "all";
  } else if (v.startsWith(RUN_PREFIX)) {
    run = v.slice(RUN_PREFIX.length);
  }
  setFocus({ constraints, run, tests: focus.tests, at: focus.at });
  rememberFocus(owner);
  renderRuns(owner, lanes);
  renderWorkspaces(owner, shown);
  d.onChange();
}

// defaultConstraints are the workspace the server's default picks (the
// most recently active listed one), for a pick made before the page adopted
// it.
function defaultConstraints() {
  const c = {};
  if (!shown.length) return c;
  for (const fc of WORKSPACE) c[fc] = shown[0].values[fc] ?? null;
  return c;
}

// pickWorkspace applies the select's choice: a workspace's host, repo and
// branch (or none of them for All workspaces), the other constraints kept,
// all runs.
function pickWorkspace() {
  const v = $("workspace").value;
  if (!remembers(owner) || v === CURRENT) return;
  const constraints = present ? Object.assign({}, focus.constraints) : {};
  for (const fc of WORKSPACE) delete constraints[fc];
  delete constraints.commit; // the Run row's: it goes back to all runs
  if (v !== ALL_WORKSPACES) {
    const p = shown[Number(v)];
    if (!p) return;
    for (const fc of WORKSPACE) constraints[fc] = p.values[fc] ?? null;
  }
  setFocus({ constraints, run: "all", tests: focus.tests, at: focus.at });
  rememberFocus(owner);
  renderWorkspaces(owner, shown);
  renderRuns(owner, lanes);
  d.onChange();
}

// focusWorkspace is the focus's workspace constraints ({host, repo, branch},
// only those it sets; NULL as null), or null when it sets none of them.
export function focusWorkspace() {
  if (!present) return null;
  const ws = {};
  for (const fc of WORKSPACE) if (has(focus.constraints, fc)) ws[fc] = focus.constraints[fc];
  return Object.keys(ws).length ? ws : null;
}

// focusRun focuses one run of the Runs mode: row is its fields (host, repo,
// branch, key and is_test; NULL as null). The constraints become the row's
// workspace, NULL kept as NULL so the focus still matches the run, the run
// its key, the scope the run's (Tests for a test run: a run picked under All
// apps may be of the other scope than its app's focus), and at is cleared. It reports false when the focus belongs to no
// single app (All).
export function focusRun(row) {
  if (!remembers(owner) || !row || !row.key) return false;
  const constraints = {};
  for (const fc of WORKSPACE) constraints[fc] = row[fc] ?? null;
  const tests = "is_test" in row ? (row.is_test ? TESTS_ONLY : "") : focus.tests;
  setFocus({ constraints, run: String(row.key), tests, at: "" });
  rememberFocus(owner);
  renderWorkspaces(owner, shown);
  renderRuns(owner, lanes);
  d.onChange();
  return true;
}

// setFocusFromURL gives app the focus a page URL names (Back or Forward to
// another entry), or the remembered one when it names none.
export function setFocusFromURL(app, f) {
  if (!remembers(app) || owner !== app) return;
  setFocus(f || recalledFocus(app));
  rememberFocus(app);
}

// renderScope shows the App | Tests switch with the focus's scope pressed;
// under All apps (no focus) it is disabled.
function renderScope(app) {
  const on = remembers(app);
  for (const b of $("ctx-scope").querySelectorAll("button")) {
    const mine = (b.dataset.tests || "") === (present ? focus.tests : "");
    b.classList.toggle("active", mine);
    b.setAttribute("aria-pressed", String(mine));
    b.disabled = !on;
    b.title = on ? b.dataset.title : "Choose an app to pick the scope";
  }
}

// pickScope switches the focus's tests scope to tests ("" or "only"):
// the workspace and the other constraints kept (with no focus yet, the
// listed default's workspace), the run and commit back to all runs, since
// a run of one scope is not a run of the other.
function pickScope(tests) {
  if (!remembers(owner) || (present && focus.tests === tests)) return;
  const constraints = present ? Object.assign({}, focus.constraints) : defaultConstraints();
  delete constraints.commit;
  setFocus({ constraints, run: "all", tests, at: present ? focus.at : "" });
  rememberFocus(owner);
  renderWorkspaces(owner, shown);
  renderRuns(owner, lanes);
  d.onChange();
}

// initFocus wires the header's workspace and run segments. deps: api (app.js's), and onChange,
// called after the user changed the focus (write the URL, refresh).
export function initFocus(deps) {
  d = deps;
  $("workspace").addEventListener("change", pickWorkspace);
  $("run").addEventListener("change", pickRun);
  for (const b of $("ctx-scope").querySelectorAll("button")) b.addEventListener("click", () => pickScope(b.dataset.tests || ""));
  $("run-clear").addEventListener("click", () => {
    $("run").value = "all";
    pickRun();
  });
}
