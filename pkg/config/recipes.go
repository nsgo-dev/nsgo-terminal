package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	segjson "github.com/segmentio/encoding/json"
)

// Recipe describes a reusable workspace/window layout template ("Workspace Recipe").
type Recipe struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	BuiltIn     bool           `json:"built_in,omitempty"`
	Windows     []RecipeWindow `json:"windows"`
}

// RecipeWindow describes one tab inside a Recipe.
type RecipeWindow struct {
	Label string      `json:"label,omitempty"`
	Tree  *RecipeNode `json:"tree,omitempty"`
}

// RecipeNode describes a split node or leaf pane inside a RecipeWindow.
type RecipeNode struct {
	Axis    string      `json:"axis,omitempty"`  // "horizontal" | "vertical"
	Ratio   float64     `json:"ratio,omitempty"` // 0.1..0.9
	First   *RecipeNode `json:"first,omitempty"`
	Second  *RecipeNode `json:"second,omitempty"`
	Label   string      `json:"label,omitempty"`
	Flavor  string      `json:"flavor,omitempty"` // "terminal" | "browser" | "diff" | "markdown" | "file"
	Dir     string      `json:"dir,omitempty"`
	Command []string    `json:"command,omitempty"`
	URL     string      `json:"url,omitempty"`
	Path    string      `json:"path,omitempty"`
}

var safeRecipeNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// DefaultRecipesDir returns ~/.config/weft/recipes (respecting XDG_CONFIG_HOME).
func DefaultRecipesDir() string {
	return filepath.Join(filepath.Dir(DefaultConfigPath()), "recipes")
}

// BuiltInRecipes returns starter workspace layout templates available out of the box.
func BuiltInRecipes() []Recipe {
	return []Recipe{
		{
			Name:        "agent-dev",
			Description: "Coding agent on the left, dev server top-right, tests bottom-right",
			BuiltIn:     true,
			Windows: []RecipeWindow{
				{
					Label: "Workspace",
					Tree: &RecipeNode{
						Axis:  "horizontal",
						Ratio: 0.58,
						First: &RecipeNode{Label: "Agent"},
						Second: &RecipeNode{
							Axis:   "vertical",
							Ratio:  0.5,
							First:  &RecipeNode{Label: "Server"},
							Second: &RecipeNode{Label: "Tests"},
						},
					},
				},
			},
		},
		{
			Name:        "agent-review",
			Description: "Terminal on the left alongside live Git Diff viewer on the right",
			BuiltIn:     true,
			Windows: []RecipeWindow{
				{
					Label: "Review",
					Tree: &RecipeNode{
						Axis:   "horizontal",
						Ratio:  0.5,
						First:  &RecipeNode{Label: "Shell"},
						Second: &RecipeNode{Label: "Git Diff", Flavor: "diff"},
					},
				},
			},
		},
		{
			Name:        "web-preview",
			Description: "Dev terminal on the left with built-in localhost Browser on the right",
			BuiltIn:     true,
			Windows: []RecipeWindow{
				{
					Label: "Preview",
					Tree: &RecipeNode{
						Axis:   "horizontal",
						Ratio:  0.48,
						First:  &RecipeNode{Label: "Dev"},
						Second: &RecipeNode{Label: "Browser", Flavor: "browser", URL: "http://127.0.0.1:3000"},
					},
				},
			},
		},
	}
}

// ValidateRecipeName ensures recipe filenames are safe and predictable.
func ValidateRecipeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("recipe name cannot be empty")
	}
	if !safeRecipeNameRe.MatchString(name) {
		return "", fmt.Errorf("invalid recipe name %q (use letters, digits, '.', '_', '-')", name)
	}
	return name, nil
}

// LoadRecipes loads user recipes from dir merged with built-in starter recipes (user recipes override by name).
func LoadRecipes(dir string) ([]Recipe, error) {
	if strings.TrimSpace(dir) == "" {
		dir = DefaultRecipesDir()
	}
	byName := map[string]Recipe{}
	for _, r := range BuiltInRecipes() {
		byName[r.Name] = r
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var r Recipe
		if err := segjson.Unmarshal(raw, &r); err != nil {
			continue
		}
		if r.Name == "" {
			r.Name = strings.TrimSuffix(e.Name(), ".json")
		}
		r.BuiltIn = false
		byName[r.Name] = r
	}
	out := make([]Recipe, 0, len(byName))
	for _, r := range byName {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].BuiltIn != out[j].BuiltIn {
			return !out[i].BuiltIn
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// GetRecipe looks up a single recipe by name.
func GetRecipe(dir, name string) (Recipe, bool, error) {
	all, err := LoadRecipes(dir)
	if err != nil {
		return Recipe{}, false, err
	}
	for _, r := range all {
		if strings.EqualFold(r.Name, strings.TrimSpace(name)) {
			return r, true, nil
		}
	}
	return Recipe{}, false, nil
}

// SaveRecipe writes a user recipe as formatted JSON into dir/<name>.json.
func SaveRecipe(dir string, r Recipe) (string, error) {
	name, err := ValidateRecipeName(r.Name)
	if err != nil {
		return "", err
	}
	r.Name = name
	r.BuiltIn = false
	if strings.TrimSpace(dir) == "" {
		dir = DefaultRecipesDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	raw, err := segjson.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	raw = append(raw, '\n')
	path := filepath.Join(dir, name+".json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return path, nil
}

// DeleteRecipe removes a user-saved recipe file from dir.
func DeleteRecipe(dir, name string) error {
	clean, err := ValidateRecipeName(name)
	if err != nil {
		return err
	}
	if strings.TrimSpace(dir) == "" {
		dir = DefaultRecipesDir()
	}
	path := filepath.Join(dir, clean+".json")
	if err := os.Remove(path); err != nil {
		return err
	}
	return nil
}
