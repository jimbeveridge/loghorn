// loghorn page focus: the workspaces and run of one app the page looks at.
// The focus is not part of the query (q): it lives in the URL as the
// parameters host, repo, branch, env, service, commit, run and at (an empty
// value is NULL), is remembered per app in localStorage, and every request
// that selects records sends it (focusJSON). With no focus the page sends
// none and the server applies its default, the most recently active
// workspace; the page adopts that one as soon as the workspaces load.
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
// for NULL; a facet absent from it is unconstrained. run is "this", "all"
// or a run key; at is an RFC 3339 time or "" (now).
export const focus = { constraints: {}, run: "this", at: "" };

let present = false; // the page has a focus; without one, none is sent
let owner = null; // the app the focus belongs to; null before the first app
let latest = 0; // the newest loadWorkspaces call; an older answer is dropped
let shown = []; // the workspaces the row lists, latest activity first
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
  focus.run = f && f.run ? f.run : "this";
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
  return { constraints, run: p.get("run") || "this", at: p.get("at") || "" };
}

// focusParams is the focus as URL parameters, "&host=…&repo=…&branch=…
// &run=…": facets in a fixed order, NULL as an empty value, run always; ""
// with no focus.
export function focusParams() {
  if (!present) return "";
  let s = "";
  for (const fc of FACETS) {
    if (!has(focus.constraints, fc)) continue;
    const v = focus.constraints[fc];
    s += "&" + fc + "=" + (v === null ? "" : enc(v));
  }
  s += "&run=" + enc(focus.run || "this");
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
  o.run = focus.run || "this";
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

// otherConstraints are the focus's constraints besides the workspace's.
function otherConstraints() {
  const o = {};
  for (const fc of FACETS) if (!WORKSPACE.includes(fc) && has(focus.constraints, fc)) o[fc] = focus.constraints[fc];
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
// none yet: the most recently active of pairs (loadWorkspaces' order), This
// run. It reports whether it did; the caller writes the URL.
export function adoptDefault(app, pairs) {
  if (present || !remembers(app) || app !== owner || !pairs || !pairs.length) return false;
  const constraints = {};
  for (const fc of WORKSPACE) constraints[fc] = pairs[0].values[fc] ?? null;
  setFocus({ constraints, run: "this", at: "" });
  rememberFocus(app);
  return true;
}

// repoName is a repo URL's last path element without .git.
function repoName(repo) {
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

// selected is the select value the focus shows: a listed workspace's index,
// ALL_WORKSPACES, or CURRENT for one the list lacks.
function selected(pairs) {
  if (!present || WORKSPACE.every((fc) => !has(focus.constraints, fc))) return ALL_WORKSPACES;
  const i = pairs.findIndex((p) => sameWorkspace(p.values));
  return i >= 0 ? String(i) : CURRENT;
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
    note.hidden = true;
    return;
  }
  shown = pairs || [];
  sel.disabled = false;
  sel.removeAttribute("title");
  const labels = wsLabels(shown);
  shown.forEach((p, i) => sel.append(option(labels[i], String(i), p.values.repo ?? "no repo")));
  const cur = selected(shown);
  if (cur === CURRENT) {
    const v = {};
    for (const fc of WORKSPACE) v[fc] = has(focus.constraints, fc) ? focus.constraints[fc] : undefined;
    const o = option(wsLabel(v, false) + " (nothing yet)", CURRENT, v.repo ?? "");
    sel.prepend(o);
  }
  sel.append(option("All workspaces", ALL_WORKSPACES));
  sel.value = cur;
  const others = shown.filter((p, i) => p.active && String(i) !== cur).length;
  note.hidden = cur === ALL_WORKSPACES || others === 0;
  note.textContent = others + (others === 1 ? " other active" : " others active");
}

// pickWorkspace applies the select's choice: a workspace's host, repo and
// branch (or none of them for All workspaces), the other constraints kept,
// This run.
function pickWorkspace() {
  const v = $("workspace").value;
  if (!remembers(owner) || v === CURRENT) return;
  const constraints = present ? Object.assign({}, focus.constraints) : {};
  for (const fc of WORKSPACE) delete constraints[fc];
  if (v !== ALL_WORKSPACES) {
    const p = shown[Number(v)];
    if (!p) return;
    for (const fc of WORKSPACE) constraints[fc] = p.values[fc] ?? null;
  }
  setFocus({ constraints, run: "this", at: focus.at });
  rememberFocus(owner);
  renderWorkspaces(owner, shown);
  d.onChange();
}

// initFocus wires the Workspace row. deps: api (app.js's), and onChange,
// called after the user changed the focus (write the URL, refresh).
export function initFocus(deps) {
  d = deps;
  $("workspace").addEventListener("change", pickWorkspace);
}
