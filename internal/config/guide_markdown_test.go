package config

import (
	"reflect"
	"testing"
)

// Every guide the house has survives being written out as Markdown and read
// back in: switching the editor to Markdown loses nothing.
func TestTheHousesGuidesRoundTripThroughMarkdown(t *testing.T) {
	cfg, err := Load("../../config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, res := range cfg.Resources {
		if res.Guide == nil {
			continue
		}
		n++
		back, err := GuideFromMarkdown(res.Guide.Markdown("sv"), res.Guide.Markdown("en"))
		if err != nil {
			t.Fatalf("%s: %v", res.ID, err)
		}
		if !reflect.DeepEqual(norm(res.Guide), norm(back)) {
			t.Errorf("%s changed on the way:\nbefore %+v\nafter  %+v", res.ID, res.Guide, back)
		}
	}
	if n == 0 {
		t.Fatal("no guides in config.yaml to try")
	}
}

// norm treats an empty list and no list alike.
func norm(g *Guide) *Guide {
	c := *g
	c.Steps = nil
	for _, st := range g.Steps {
		if len(st.Points) == 0 {
			st.Points = nil
		}
		if len(st.PointsEN) == 0 {
			st.PointsEN = nil
		}
		if len(st.Images) == 0 {
			st.Images = nil
		}
		c.Steps = append(c.Steps, st)
	}
	return &c
}

func TestGuideMarkdown(t *testing.T) {
	sv := "# Snabbstart\n\n## Hämta\nKoden är ${KOD}.\n- Ta nyckeln\n> Lås efter dig.\n![Skåpet](uploads/ab.jpg)\n![Nyckeln](guides/x.jpg)\n\n## Lämna\n- Häng tillbaka"
	en := "## Collect\n- The code is ${KOD}.\n![The cabinet](whatever.jpg)"
	g, err := GuideFromMarkdown(sv, en)
	if err != nil {
		t.Fatal(err)
	}
	if g.Title != "Snabbstart" || len(g.Steps) != 2 {
		t.Fatalf("%+v", g)
	}
	st := g.Steps[0]
	if st.Title != "Hämta" || len(st.Points) != 2 || st.Important != "Lås efter dig." || len(st.Images) != 2 {
		t.Errorf("step 1: %+v", st)
	}
	if st.TitleEN != "Collect" || st.Images[0].File != "uploads/ab.jpg" || st.Images[0].AltEN != "The cabinet" || st.Images[1].AltEN != "" {
		t.Errorf("step 1 in English: %+v", st)
	}
	if _, err := GuideFromMarkdown("- a point before any step", ""); err == nil {
		t.Error("a point before the first step was accepted")
	}
	if _, err := GuideFromMarkdown("## Ett", "## One\n## Two"); err == nil {
		t.Error("more English steps than Swedish were accepted")
	}
	if g, err := GuideFromMarkdown("  \n", ""); err != nil || g != nil {
		t.Errorf("empty = %v, %v", g, err)
	}
}
