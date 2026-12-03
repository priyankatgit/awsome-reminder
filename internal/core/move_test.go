package core

import (
	"reflect"
	"testing"
)

func tagIDs(t *testing.T, e *env, tag string) []string {
	t.Helper()
	v, err := e.c.View()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range v.Tags {
		if g.Tag == tag {
			ids := []string{}
			for _, it := range g.Items {
				ids = append(ids, it.ID)
			}
			return ids
		}
	}
	return []string{}
}

func TestMoveInTagReorders(t *testing.T) {
	e := newEnv(t)
	a := mustCapture(t, e, "a #pmx")
	b := mustCapture(t, e, "b #pmx !high")
	c := mustCapture(t, e, "c #pmx")
	if got := tagIDs(t, e, "pmx"); !reflect.DeepEqual(got, []string{b.ID, a.ID, c.ID}) {
		t.Fatalf("before %v", got)
	}
	if err := e.c.MoveInTag(c.ID, "pmx", "pmx", []string{c.ID, a.ID, b.ID}); err != nil {
		t.Fatal(err)
	}
	if got := tagIDs(t, e, "pmx"); !reflect.DeepEqual(got, []string{c.ID, a.ID, b.ID}) {
		t.Fatalf("after %v", got)
	}
	// A new item, never placed, goes below the placed ones.
	d := mustCapture(t, e, "d #pmx !high")
	if got := tagIDs(t, e, "pmx"); !reflect.DeepEqual(got, []string{c.ID, a.ID, b.ID, d.ID}) {
		t.Fatalf("new %v", got)
	}
}

func TestMoveInTagMovesBetweenTags(t *testing.T) {
	e := newEnv(t)
	a := mustCapture(t, e, "a")
	b := mustCapture(t, e, "b #pmx #ops")
	x := mustCapture(t, e, "x #pmx")
	if err := e.c.MoveInTag(a.ID, "inbox", "pmx", []string{x.ID, a.ID, b.ID}); err != nil {
		t.Fatal(err)
	}
	if g, _ := e.st.Get(a.ID); !reflect.DeepEqual(g.Tags, []string{"pmx"}) {
		t.Fatalf("tags %v", g.Tags)
	}
	if got := tagIDs(t, e, "pmx"); !reflect.DeepEqual(got, []string{x.ID, a.ID, b.ID}) {
		t.Fatalf("pmx %v", got)
	}
	// The tag is replaced in place; the other tags stay.
	if err := e.c.MoveInTag(b.ID, "pmx", "inbox", []string{b.ID}); err != nil {
		t.Fatal(err)
	}
	if g, _ := e.st.Get(b.ID); !reflect.DeepEqual(g.Tags, []string{"inbox", "ops"}) {
		t.Fatalf("tags %v", g.Tags)
	}
	if err := e.c.MoveInTag(b.ID, "ops", "Bad Tag", nil); err != ErrBadTag {
		t.Fatalf("err %v", err)
	}
}
