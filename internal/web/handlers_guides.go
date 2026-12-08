package web

import (
	"html/template"
	"net/http"
	"regexp"

	"github.com/mikaelo/booking.rudbeckia.nu/internal/config"
	"github.com/mikaelo/booking.rudbeckia.nu/internal/i18n"
)

// A guide is a resource's quick start: numbered steps with pictures, written
// in config.yaml next to the resource it belongs to. The guides have a tab
// of their own, and each resource and each confirmation links to its guide.

// guideSecret matches a ${NAME} in a guide's text.
var guideSecret = regexp.MustCompile(`\$\{([A-Z0-9_]+)\}`)

// guideText fills in the ${NAME}s in a piece of guide text. The values come
// from the environment (GUIDE_<NAME>), so the code to a lock can be shown to
// the house without being written into a configuration file that is public.
// A name nobody has set is shown as dots rather than as a blank or the name.
func (s *Server) guideText(text string) string {
	return guideSecret.ReplaceAllStringFunc(text, func(m string) string {
		if val, ok := s.rt.GuideSecrets[m[2:len(m)-1]]; ok {
			return val
		}
		return "••••"
	})
}

func (s *Server) guideTexts(texts []string) []string {
	out := make([]string, len(texts))
	for i, text := range texts {
		out[i] = s.guideText(text)
	}
	return out
}

// guideTitle names a resource's guide: its own title, or "Snabbstart: Elcykeln".
func (s *Server) guideTitle(lang i18n.Lang, res config.Resource) string {
	if res.Guide != nil {
		if title := res.Guide.TitleFor(string(lang)); title != "" {
			return title
		}
	}
	return i18n.T(lang, "guide.quickstart", res.NameFor(string(lang)))
}

// handleGuides lists every guide the reader may see.
func (s *Server) handleGuides(w http.ResponseWriter, r *http.Request, v *view) {
	groups := s.conf().GroupedWhere(func(res config.Resource) bool {
		return res.HasGuide() && s.opened(v.Role.Preview(), res)
	})
	v.Title = i18n.T(v.Lang, "nav.guides")
	v.Data = map[string]any{"Groups": groups}
	s.render(w, r, http.StatusOK, "guides.html", v)
}

func (s *Server) handleGuide(w http.ResponseWriter, r *http.Request, v *view) {
	res, ok := s.lookup(v.Role, r.PathValue("id"))
	if !ok || !res.Active() || !res.HasGuide() {
		s.errorPage(w, r, http.StatusNotFound, "guide.none", "error.checklink.home")
		return
	}
	v.Title = s.guideTitle(v.Lang, res)
	v.Data = map[string]any{"Resource": res, "Guide": res.Guide}
	s.render(w, r, http.StatusOK, "guide.html", v)
}

// inlineMarkdown is the little Markdown a guide's sentences may carry:
// **bold**, `code` and [links](https://...). Everything else is shown as
// typed. The text is escaped first, so nothing in it can become markup.
var (
	mdBold = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	mdCode = regexp.MustCompile("`([^`]+)`")
	mdLink = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^)\s]+)\)`)
)

func inlineMarkdown(text string) template.HTML {
	out := template.HTMLEscapeString(text)
	out = mdLink.ReplaceAllString(out, `<a href="$2" target="_blank" rel="noopener">$1</a>`)
	out = mdBold.ReplaceAllString(out, `<strong>$1</strong>`)
	out = mdCode.ReplaceAllString(out, `<code>$1</code>`)
	return template.HTML(out)
}
