// loghorn page focus: the environment and workspaces of one app the page
// looks at. The focus is not part of the query (q): it lives in the URL as
// the parameters host, repo, branch, env, service and commit (an empty value
// is NULL; env=* is All environments; an older page's run, at and tests are
// dropped as they are read: dropLegacyFocus), is remembered per app in
// localStorage, and every request that selects records sends it (focusJSON,
// which leaves All environments out: no env condition). The environment is
// adopted first (adoptEnv: the chosen one when the app has it, else dev/app,
// else the newest), so old state never lands on an empty view; with no focus
// yet, the page then adopts the most recently active workspace of that
// environment. The header's path: app › environment › workspace. Every
// value reaches the DOM through textContent or attributes.

import { ALL_ENVS, DEV_APP, ENV_FILTER_MIN, dropLegacyFocus, envFromParams, envList, filterEnvs, pickEnv } from "./envs.js";

const $ = (id) => document.getElementById(id);
const enc = encodeURIComponent;

const ALL_APPS = "*";
const FACETS = ["host", "repo", "branch", "env", "service", "commit"];
const WORKSPACE = ["host", "repo", "branch"];
const KEY = "loghorn.focus."; // localStorage: loghorn.focus.<app> = the focus's URL parameters
const ALL_WORKSPACES = "all"; // the select's value for All workspaces
const CURRENT = "current"; // the select's value for a focus no listed workspace matches

// focus is the page's focus: constraints maps a facet to a string, or null
// for NULL; a facet absent from it is unconstrained, and env is ALL_ENVS for
// All environments (never null).
export const focus = { constraints: {} };

let present = false; // the page has a focus; without one, none is sent
let pendingEnv = ""; // with no focus yet, the env adoptEnv chose; adoptDefault makes the focus
let latestEnvs = 0; // the newest loadEnvs call; an older answer is dropped
let envs = []; // the app's environments the box lists, newest first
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
  pendingEnv = "";
  focus.constraints = f ? Object.assign({}, f.constraints) : {};
}

// envAll reports whether the focus is on All environments.
const envAll = () => present && focus.constraints.env === ALL_ENVS;

// sent are the focus's constraints as requests carry them: All environments
// is no env condition.
function sent(constraints) {
  const o = Object.assign({}, constraints);
  if (o.env === ALL_ENVS || o.env === null || o.env === "") delete o.env;
  return o;
}

// focusFromParams reads a focus from URL parameters (p is left as it is);
// null when they hold no facet. An older page's keys (run, at) are dropped,
// and its tests=only reads as env dev/test.
export function focusFromParams(p) {
  p = new URLSearchParams(p);
  const env = envFromParams(p); // the old tests=only is dev/test; adoptEnv checks it
  dropLegacyFocus(p);
  if (env === null && !FACETS.some((fc) => p.has(fc))) return null;
  const constraints = {};
  for (const fc of FACETS) {
    if (fc === "env" || !p.has(fc)) continue;
    const v = p.get(fc);
    constraints[fc] = v === "" ? null : v;
  }
  if (env !== null) constraints.env = env;
  return { constraints };
}

// focusParams is the focus as URL parameters, "&host=…&repo=…&branch=…
// &env=…": facets in a fixed order, NULL as an empty value; "" with no
// focus.
export function focusParams() {
  if (!present) return "";
  let s = "";
  for (const fc of FACETS) {
    if (!has(focus.constraints, fc)) continue;
    const v = focus.constraints[fc];
    s += "&" + fc + "=" + (v === null ? "" : enc(v));
  }
  return s;
}

// focusJSON is the focus as the server reads it (q.focus, ?focus=); null
// with no focus, so the request carries none and the server's default
// applies.
export function focusJSON() {
  if (!present) return null;
  const o = {};
  const c = sent(focus.constraints);
  for (const fc of FACETS) if (has(c, fc)) o[fc] = c[fc];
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

// recalledFocus is app's remembered focus, or null. An older page's keys in
// it are dropped as it is read (focusFromParams); one holding only those
// (run=all) is none.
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
  envs = [];
  pendingEnv = "";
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

// otherConstraints are the focus's constraints besides the workspace's, as
// requests carry them; with no focus yet, the env adoptEnv chose.
function otherConstraints() {
  const o = {};
  const c = sent(present ? focus.constraints : { env: pendingEnv });
  for (const fc of FACETS) if (!WORKSPACE.includes(fc) && has(c, fc)) o[fc] = c[fc];
  return o;
}

const lastMs = (p) => {
  const t = Date.parse(p.last);
  return isNaN(t) ? 0 : t;
};

// loadWorkspaces fetches app's workspaces (host × repo × branch pairs
// among the records the focus's other constraints keep), latest activity
// first. mine is the caller's sequence number; the answer is null when a
// newer call superseded this one. Under All apps or All environments there
// are none. A failed fetch lists none, so the rest of the page still loads.
export async function loadWorkspaces(app, mine) {
  latest = mine;
  if (!remembers(app) || envAll()) return [];
  let path = "/api/focus/facets?pairs=" + WORKSPACE.join(",") + "&app=" + enc(app);
  const others = otherConstraints();
  if (Object.keys(others).length) path += "&focus=" + enc(JSON.stringify(others));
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

// adoptDefault makes the page's focus when app has none yet: the env
// adoptEnv chose and the most recently active of pairs (loadWorkspaces'
// order, loaded in that env); with no pairs, the env alone. Until
// then requests carry no focus, so the server's default (dev/app, the latest
// workspace) applies. It reports whether it made one; the caller writes the
// URL.
export function adoptDefault(app, pairs) {
  if (present || !remembers(app) || app !== owner) return false;
  const named = !!(pairs && pairs.length);
  if (!named && !pendingEnv) return false;
  const constraints = {};
  if (pendingEnv) constraints.env = pendingEnv;
  if (named) for (const fc of WORKSPACE) constraints[fc] = pairs[0].values[fc] ?? null;
  setFocus({ constraints });
  rememberFocus(app);
  return true;
}

// needsDefault reports whether app has no focus yet: adoptDefault makes it.
export function needsDefault(app) {
  return remembers(app) && app === owner && !present;
}

// ---- the environment box ----

// loadEnvs fetches app's environments, newest first. mine is the caller's
// sequence number; the answer is null when a newer call superseded this
// one. Under All apps there are none; a failed fetch lists none.
export async function loadEnvs(app, mine) {
  latestEnvs = mine;
  if (!remembers(app)) return [];
  let data = null;
  try {
    data = await d.api("GET", "/api/focus/facets?app=" + enc(app) + "&facets=env");
  } catch {
    data = null;
  }
  if (mine !== latestEnvs) return null;
  return envList(data && data.facets ? data.facets.env : null);
}

// adoptEnv makes the focus's environment one app has (pickEnv): the
// focus's when it is All or listed, else the default. With no focus yet it
// only notes the default (pendingEnv) for adoptDefault, so nothing is sent
// before the workspace is named. It reports whether the env requests carry
// changed: with no focus, the server's default env is dev/app. An app with
// no environments yet keeps its focus as it is.
export function adoptEnv(app, list) {
  if (!remembers(app) || app !== owner || !list || !list.length) return false;
  if (!present) {
    pendingEnv = pickEnv(null, list);
    return pendingEnv !== DEV_APP;
  }
  const was = sent(focus.constraints).env ?? null;
  const env = pickEnv(focus.constraints.env ?? null, list);
  if (focus.constraints.env === env) return false;
  focus.constraints.env = env;
  rememberFocus(app);
  return (env === ALL_ENVS ? null : env) !== was;
}

// renderEnvs draws the environment box: All environments, then app's
// environments (list) that #env-filter's text matches, the focus's always
// listed. The filter shows when the list is long (ENV_FILTER_MIN). Under
// All apps the box is disabled and shows "—".
export function renderEnvs(app, list) {
  const sel = $("env");
  const filter = $("env-filter");
  sel.replaceChildren();
  if (!remembers(app)) {
    envs = [];
    sel.append(option("—", ""));
    sel.disabled = true;
    sel.title = "Choose an app to pick an environment";
    sel.style.width = "";
    filter.hidden = true;
    filter.value = "";
    return;
  }
  envs = list || [];
  sel.disabled = false;
  filter.hidden = envs.length < ENV_FILTER_MIN;
  if (filter.hidden) filter.value = "";
  const cur = present ? focus.constraints.env || ALL_ENVS : pendingEnv || ALL_ENVS;
  sel.append(option("All environments", ALL_ENVS, "every environment: no env condition"));
  const listed = filterEnvs(envs, filter.value);
  if (cur !== ALL_ENVS && !listed.includes(cur)) listed.unshift(cur);
  for (const e of listed) sel.append(option(e, e));
  sel.value = cur;
  fullTitle(sel); // sized to the chosen env; CSS's width covers no measure
}

// pickEnvBox applies the environment box's choice: a listed environment
// keeps the workspace; All environments drops it (the workspace row is off
// under All). Either way an old link's commit constraint goes.
function pickEnvBox() {
  const v = $("env").value;
  if (!remembers(owner) || !v || (present && focus.constraints.env === v)) return;
  const constraints = present ? Object.assign({}, focus.constraints) : defaultConstraints();
  delete constraints.commit;
  if (v === ALL_ENVS) for (const fc of WORKSPACE) delete constraints[fc];
  constraints.env = v;
  setFocus({ constraints });
  rememberFocus(owner);
  renderEnvs(owner, envs);
  renderWorkspaces(owner, shown);
  d.onChange();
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
// active. Under All apps or All environments the row is disabled and shows
// "—".
export function renderWorkspaces(app, pairs) {
  const sel = $("workspace");
  const note = $("workspace-others");
  sel.replaceChildren();
  if (!remembers(app) || envAll()) {
    shown = [];
    sel.append(option("—", ""));
    sel.disabled = true;
    sel.title = remembers(app) ? "Choose an environment to pick a workspace" : "Choose an app to pick a workspace";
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
// branch (or none of them for All workspaces), the other constraints kept
// but an old link's commit.
function pickWorkspace() {
  const v = $("workspace").value;
  if (!remembers(owner) || v === CURRENT) return;
  const constraints = present ? Object.assign({}, focus.constraints) : {};
  for (const fc of WORKSPACE) delete constraints[fc];
  delete constraints.commit;
  if (v !== ALL_WORKSPACES) {
    const p = shown[Number(v)];
    if (!p) return;
    for (const fc of WORKSPACE) constraints[fc] = p.values[fc] ?? null;
  }
  setFocus({ constraints });
  rememberFocus(owner);
  renderWorkspaces(owner, shown);
  d.onChange();
}

// setFocusFromURL gives app the focus a page URL names (Back or Forward to
// another entry), or the remembered one when it names none.
export function setFocusFromURL(app, f) {
  if (!remembers(app) || owner !== app) return;
  setFocus(f || recalledFocus(app));
  rememberFocus(app);
}

// initFocus wires the header's environment and workspace segments.
// deps: api (app.js's), and onChange, called after the user changed the
// focus (write the URL, refresh).
export function initFocus(deps) {
  d = deps;
  $("env").addEventListener("change", pickEnvBox);
  $("env-filter").addEventListener("input", () => renderEnvs(owner, envs));
  $("workspace").addEventListener("change", pickWorkspace);
}
