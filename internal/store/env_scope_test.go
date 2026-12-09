package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/jimbeveridge/loghorn/internal/query"
	"github.com/jimbeveridge/loghorn/internal/record"
)

// envFocus is f with env constrained to env.
func envFocus(f query.Focus, env string) query.Focus {
	if f.Constraints == nil {
		f.Constraints = map[query.Facet]*string{}
	}
	f.Constraints[query.FacetEnv] = &env
	return f
}

// envRecs is shop's instance I1 on fix-bids writing B (no test key, dev/app)
// then A (test.case.name, dev/test): one process split between two
// environments; then two test processes (T-a, T-b) of test run T1 by
// test.run.id: ids 1-4.
func envRecs(base time.Time) []record.Record {
	test := func(r record.Record) record.Record {
		r.Fields["test.case.name"] = "Test" + r.Fields["message"].(string)
		return r
	}
	inst := func(id string, at time.Duration, kv ...string) record.Record {
		return identRec(base.Add(at), id, ws("fix-bids", append([]string{"service.name", "shop-api", "service.instance.id", id}, kv...)...)...)
	}
	return []record.Record{
		identRec(base, "B", ws("fix-bids", "service.name", "shop-api", "service.instance.id", "I1")...),
		test(identRec(base.Add(time.Minute), "A", ws("fix-bids", "service.name", "shop-api", "service.instance.id", "I1")...)),
		test(inst("T-a", 2*time.Minute, "test.run.id", "T1")),
		test(inst("T-b", 3*time.Minute, "test.run.id", "T1")),
	}
}

// TestQueryFocusEnvSplitProcess: a process whose records split shows only
// its test records under dev/test, only the others under dev/app, and both
// with no env; facet values follow the env.
func TestQueryFocusEnvSplitProcess(t *testing.T) {
	s := New(ModeHistorical)
	defer s.Close()
	ids := addAll(s, envRecs(focusBase()))
	ctx := context.Background()
	f := query.WorktreeFocus("", nil, sp("git@github.com:me/shop.git"), sp("fix-bids"))
	if got := rowSeqs(focusQuery(t, s, "shop", &f)); !reflect.DeepEqual(got, ids) {
		t.Errorf("no env = %v; want %v", got, ids)
	}
	for _, c := range []struct {
		env  string
		want []int
	}{
		{record.EnvDevApp, ids[:1]},
		{record.EnvDevTest, ids[1:]},
	} {
		ef := envFocus(f, c.env)
		if got := rowSeqs(focusQuery(t, s, "shop", &ef)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("env %s = %v; want %v", c.env, got, c.want)
		}
	}
	vals, err := s.FacetValues(ctx, envFocus(query.Focus{App: "shop"}, record.EnvDevApp), []query.Facet{query.FacetBranch})
	if err != nil || len(vals[query.FacetBranch]) != 1 || vals[query.FacetBranch][0].N != 1 {
		t.Errorf("dev/app branch values %+v, %v", vals, err)
	}
}
