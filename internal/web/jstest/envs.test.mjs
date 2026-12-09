import test from "node:test";
import assert from "node:assert/strict";
import { ALL_ENVS, DEV_APP, DEV_TEST, ENV_FILTER_MIN, envList, filterEnvs, defaultEnv, pickEnv, envFromParams, dropLegacyFocus } from "../static/envs.js";

test("constants", () => {
  assert.equal(ALL_ENVS, "*");
  assert.equal(DEV_APP, "dev/app");
  assert.equal(DEV_TEST, "dev/test");
  assert.equal(ENV_FILTER_MIN, 6);
});
test("envList orders newest first", () => {
  assert.deepEqual(envList([{ value: "dev/app", last: "2026-12-08T10:00:00Z" }, { value: "dev/test", last: "2026-12-08T11:00:00Z" }, { value: null, last: "2026-12-08T12:00:00Z" }]), ["dev/test", "dev/app"]);
});
test("envList breaks ties by text and survives junk", () => {
  assert.deepEqual(envList([{ value: "b", last: "2026-12-08T10:00:00Z" }, { value: "a", last: "2026-12-08T10:00:00Z" }, null, { value: "" }]), ["a", "b"]);
  assert.deepEqual(envList(null), []);
});
test("defaultEnv prefers dev/app, else newest, else none", () => {
  assert.equal(defaultEnv(["dev/test", "dev/app"]), "dev/app");
  assert.equal(defaultEnv(["dev/test"]), "dev/test");
  assert.equal(defaultEnv([]), "");
});
test("pickEnv keeps a listed env or All, drops an unknown one", () => {
  assert.equal(pickEnv("dev/test", ["dev/app", "dev/test"]), "dev/test");
  assert.equal(pickEnv("*", ["dev/app"]), "*");
  assert.equal(pickEnv("production", ["dev/test", "dev/app"]), "dev/app"); // retired deployment value
  assert.equal(pickEnv("dev/test", ["dev/app"]), "dev/app"); // old tests=only, app has no tests
  assert.equal(pickEnv(null, ["dev/test", "dev/app"]), "dev/app"); // not chosen
  assert.equal(pickEnv("", ["dev/test"]), "dev/test");
});
test("envFromParams maps the old tests=only", () => {
  assert.equal(envFromParams(new URLSearchParams("run=all&tests=only")), "dev/test");
  assert.equal(envFromParams(new URLSearchParams("run=all&env=dev/app&tests=only")), "dev/app");
  assert.equal(envFromParams(new URLSearchParams("run=all")), null);
  assert.equal(envFromParams(new URLSearchParams("run=all&env=")), null);
  assert.equal(envFromParams(new URLSearchParams("run=all&env=*")), "*");
});
test("filterEnvs matches case-insensitively", () => {
  assert.deepEqual(filterEnvs(["dev/app", "dev/test", "gcp/app"], "TEST"), ["dev/test"]);
  assert.deepEqual(filterEnvs(["dev/app", "dev/test"], ""), ["dev/app", "dev/test"]);
});
test("dropLegacyFocus deletes the legacy keys", () => {
  const p = new URLSearchParams("app=shop&run=this&at=2026-01-01T00:00:00Z&branch=main");
  assert.equal(dropLegacyFocus(p), true);
  assert.equal(p.toString(), "app=shop&branch=main");
  const q = new URLSearchParams("app=shop&branch=main");
  assert.equal(dropLegacyFocus(q), false);
  assert.equal(q.toString(), "app=shop&branch=main");
});
test("dropLegacyFocus drops tests after envFromParams read it", () => {
  const p = new URLSearchParams("app=shop&tests=only");
  assert.equal(envFromParams(p), "dev/test");
  assert.equal(dropLegacyFocus(p), true);
  assert.equal(p.toString(), "app=shop");
});
