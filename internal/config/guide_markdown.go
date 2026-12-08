package config

import (
	"fmt"
	"regexp"
	"strings"
)

// A guide is edited as Markdown, one text per language, and stored as steps.
// The page draws the steps — numbered, with their pictures beside them and the
// one thing not to miss in a box — so the Markdown says what goes where rather
// than how it looks:
//
//	# Eget namn på guiden          (frivilligt)
//	## Lås upp & kontrollera       ett steg
//	- Sätt in batteriet.           en punkt (en vanlig rad blir också en punkt)
//	> Ta med batteriet.            det viktiga
//	![Batteriet](uploads/ab12.jpg) en bild
//
// The steps of the two languages are paired in order. The pictures come from
// the Swedish text; a picture in the English text only gives the English
// description of the Swedish picture in the same place.

var imageLine = regexp.MustCompile(`^!\[([^\]]*)\]\(([^)\s]+)\)$`)

type mdStep struct {
	title     string
	points    []string
	important []string
	images    []GuideImage
}

type mdGuide struct {
	title string
	steps []mdStep
}

func parseGuideMarkdown(src, lang string) (mdGuide, error) {
	var g mdGuide
	for n, raw := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## ") || line == "##" {
			g.steps = append(g.steps, mdStep{title: strings.TrimSpace(strings.TrimPrefix(line, "##"))})
			continue
		}
		if strings.HasPrefix(line, "# ") {
			if len(g.steps) > 0 {
				return g, fmt.Errorf("%s, line %d: the guide's title (#) goes before the first step", lang, n+1)
			}
			g.title = strings.TrimSpace(line[2:])
			continue
		}
		if len(g.steps) == 0 {
			return g, fmt.Errorf("%s, line %d: start a step with a heading (## ...) before %q", lang, n+1, line)
		}
		st := &g.steps[len(g.steps)-1]
		switch {
		case imageLine.MatchString(line):
			m := imageLine.FindStringSubmatch(line)
			st.images = append(st.images, GuideImage{File: m[2], Alt: strings.TrimSpace(m[1])})
		case strings.HasPrefix(line, ">"):
			st.important = append(st.important, strings.TrimSpace(strings.TrimPrefix(line, ">")))
		case strings.HasPrefix(line, "- "), strings.HasPrefix(line, "* "):
			st.points = append(st.points, strings.TrimSpace(line[2:]))
		default:
			// A plain line is a point too: nobody should have to know that
			// the list needs dashes.
			st.points = append(st.points, line)
		}
	}
	return g, nil
}

// GuideFromMarkdown builds a guide from its Swedish and English Markdown.
// Both empty means no guide.
func GuideFromMarkdown(sv, en string) (*Guide, error) {
	svg, err := parseGuideMarkdown(sv, "Swedish")
	if err != nil {
		return nil, err
	}
	eng, err := parseGuideMarkdown(en, "English")
	if err != nil {
		return nil, err
	}
	if len(svg.steps) == 0 && len(eng.steps) == 0 {
		return nil, nil
	}
	if len(eng.steps) > len(svg.steps) {
		return nil, fmt.Errorf("the English text has %d steps and the Swedish %d: every step needs its Swedish", len(eng.steps), len(svg.steps))
	}
	g := &Guide{Title: svg.title, TitleEN: eng.title}
	for i, s := range svg.steps {
		step := GuideStep{Title: s.title, Points: s.points, Important: strings.Join(s.important, " "), Images: s.images}
		if i < len(eng.steps) {
			e := eng.steps[i]
			step.TitleEN, step.PointsEN, step.ImportantEN = e.title, e.points, strings.Join(e.important, " ")
			for j := range step.Images {
				if j < len(e.images) {
					step.Images[j].AltEN = e.images[j].Alt
				}
			}
		}
		g.Steps = append(g.Steps, step)
	}
	return g, nil
}

// Markdown writes a guide out in one language, as the form edits it. The
// English text carries the pictures too, so that each English description
// has something to sit next to.
func (g *Guide) Markdown(lang string) string {
	if g == nil {
		return ""
	}
	en := lang == "en"
	var b strings.Builder
	if t := g.Title; !en && t != "" {
		b.WriteString("# " + t + "\n\n")
	} else if en && g.TitleEN != "" {
		b.WriteString("# " + g.TitleEN + "\n\n")
	}
	for i, st := range g.Steps {
		if en && st.TitleEN == "" && len(st.PointsEN) == 0 && st.ImportantEN == "" {
			// No English for this step, nor any after it worth pairing.
			if !laterEnglish(g.Steps[i:]) {
				break
			}
		}
		title, points, important := st.Title, st.Points, st.Important
		if en {
			title, points, important = st.TitleEN, st.PointsEN, st.ImportantEN
		}
		b.WriteString("## " + title + "\n")
		for _, p := range points {
			b.WriteString("- " + p + "\n")
		}
		if important != "" {
			b.WriteString("> " + important + "\n")
		}
		for _, im := range st.Images {
			alt := im.Alt
			if en {
				alt = im.AltEN
			}
			b.WriteString("![" + alt + "](" + im.File + ")\n")
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func laterEnglish(steps []GuideStep) bool {
	for _, st := range steps {
		if st.TitleEN != "" || len(st.PointsEN) > 0 || st.ImportantEN != "" {
			return true
		}
	}
	return false
}
