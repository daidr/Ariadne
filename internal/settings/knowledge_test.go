package settings

import (
	"path/filepath"
	"testing"
)

func TestPersonalKnowledgeConversion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	open := func() *Store {
		t.Helper()
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	const rule = "Sample: use  two spaces"
	if _, err := s.UpdateWork(Object{"instructions": "Keep this\n" + rule}); err != nil {
		t.Fatal(err)
	}
	before := s.PreviewInstructions()
	if len(before) != 2 || before[1].Body != rule || len(s.PersonalKnowledge()) != 0 {
		t.Fatal(before)
	}
	if err := s.ChangePersonalKnowledge("convert", before[1].ID, "stale", "", 0, false); err == nil {
		t.Fatal("accepted a stale preview")
	}
	if err := s.ChangePersonalKnowledge("convert", before[1].ID, rule, "", 0, false); err != nil {
		t.Fatal(err)
	}
	s = open()
	if s.Work()["instructions"] != "Keep this" || len(s.SharedKnowledge("")) != 0 || len(s.SharedKnowledge("p1")) != 0 || len(s.PersonalKnowledge()) != 1 {
		t.Fatal(s.Work(), s.PersonalKnowledge())
	}
	k := s.PersonalKnowledge()[0]
	if err := s.ChangePersonalKnowledge("share", k.ID, "", "p1", k.Revision, true); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePersonalKnowledge("forget", k.ID, "", "", k.Revision, false); err == nil {
		t.Fatal("accepted a stale revision")
	}
	s = open()
	hits := s.SharedKnowledge("p1")
	if len(hits) != 1 || hits[0].Body != rule || hits[0].ID != "" || len(hits[0].Recipients) != 0 || len(s.SharedKnowledge("p2")) != 0 {
		t.Fatal(hits)
	}
	if err := s.ForgetProject("p1"); err != nil {
		t.Fatal(err)
	}
	if len(s.SharedKnowledge("p1")) != 0 {
		t.Fatal("share survived deletion")
	}
	k = s.PersonalKnowledge()[0]
	if err := s.ChangePersonalKnowledge("restore", k.ID, "", "", k.Revision, false); err != nil {
		t.Fatal(err)
	}
	s = open()
	if s.Work()["instructions"] != "Keep this\n"+rule || len(s.PersonalKnowledge()) != 0 {
		t.Fatal(s.Work(), s.PersonalKnowledge())
	}
}

func TestPersonalKnowledgeRestoreLayout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const rules = "规则 A\n  子规则 B\n\n规则 C\n规则 A"
	if _, err := s.UpdateWork(Object{"instructions": rules}); err != nil {
		t.Fatal(err)
	}
	convert := func(i int) PersonalEntry {
		t.Helper()
		k := s.PreviewInstructions()[i]
		if err := s.ChangePersonalKnowledge("convert", k.ID, k.Body, "", 0, false); err != nil {
			t.Fatal(err)
		}
		return s.PersonalKnowledge()[0]
	}
	a := convert(0)
	if got := s.Work()["instructions"]; got != "  子规则 B\n\n规则 C\n规则 A" {
		t.Fatalf("indentation changed: %q", got)
	}
	c := convert(1)
	b := convert(0)
	last := convert(0)
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []PersonalEntry{a, b, c, last} {
		if err := s.ChangePersonalKnowledge("restore", k.ID, "", "", k.Revision, false); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.Work()["instructions"]; got != rules {
		t.Fatalf("restore changed text: %q", got)
	}
}
