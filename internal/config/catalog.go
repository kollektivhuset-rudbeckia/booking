package config

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// The catalogue — the categories and the things that can be booked — is
// edited in the admin view and kept in the database, one YAML document per
// category and per resource. YAML rather than columns, because it is the same
// shape config.yaml has always had: the validation below is the one the file
// went through, an export is a copy and paste, and the audit log can show a
// change as a readable diff.
//
// The site settings stay in config.yaml. They change once in a blue moon and
// belong to whoever runs the server, not to the people who look after bikes.

// Assemble builds a whole configuration from the site settings and the stored
// documents, in order, and validates it exactly as Load validates a file. It
// is also how a change is tried out before it is saved: assemble the catalogue
// with the change in it, and keep it only if this says yes.
func Assemble(site Site, categories, resources []string) (*Config, error) {
	c := Config{Site: site}
	for _, doc := range categories {
		cat, err := ParseCategory(doc)
		if err != nil {
			return nil, err
		}
		c.Categories = append(c.Categories, cat)
	}
	for _, doc := range resources {
		res, err := ParseResource(doc)
		if err != nil {
			return nil, err
		}
		c.Resources = append(c.Resources, res)
	}
	if err := c.normalize(); err != nil {
		return nil, err
	}
	return &c, nil
}

// ParseCategory reads one stored category. Unknown keys are refused, like in
// config.yaml, so a typo is a complaint rather than a silently ignored line.
func ParseCategory(doc string) (Category, error) {
	var cat Category
	if err := strictYAML(doc, &cat); err != nil {
		return Category{}, fmt.Errorf("category: %w", err)
	}
	return cat, nil
}

// ParseResource reads one stored resource.
func ParseResource(doc string) (Resource, error) {
	var res Resource
	if err := strictYAML(doc, &res); err != nil {
		return Resource{}, fmt.Errorf("resource: %w", err)
	}
	return res, nil
}

func strictYAML(doc string, out any) error {
	dec := yaml.NewDecoder(strings.NewReader(doc))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		return err
	}
	return nil
}

// MarshalCategory and MarshalResource write the stored form. Empty fields are
// left out, so a document says only what was chosen.
func MarshalCategory(c Category) (string, error) { return marshal(c) }
func MarshalResource(r Resource) (string, error) { return marshal(r) }

func marshal(v any) (string, error) {
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return b.String(), nil
}

// CategoryIDs lists the categories in order.
func (c *Config) CategoryIDs() []string {
	out := make([]string, 0, len(c.Categories))
	for _, cat := range c.Categories {
		out = append(out, cat.ID)
	}
	return out
}
