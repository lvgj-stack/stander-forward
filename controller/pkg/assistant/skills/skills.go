package skills

import (
	"embed"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/Mr-LvGJ/stander/pkg/assistant/policy"
	"gopkg.in/yaml.v3"
)

//go:embed */SKILL.md
var builtin embed.FS

type Skill struct {
	Name, Scope              string
	Keywords, Tools, Initial []string
	Guide                    string `yaml:"-"`
}

var ErrSkill = errors.New("技能不存在或配置无效")

func Load(dir string) ([]Skill, error) {
	var skills []Skill
	seen := map[string]bool{}
	roots := []fs.FS{builtin}
	if dir != "" {
		roots = append(roots, os.DirFS(dir))
	}
	for _, root := range roots {
		names, err := fs.Glob(root, "*/SKILL.md")
		if err != nil || len(names) > 64 {
			return nil, ErrSkill
		}
		for _, name := range names {
			b, err := fs.ReadFile(root, name)
			if err != nil || len(b) > 16384 {
				return nil, ErrSkill
			}
			head, body, ok := strings.Cut(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n---\n")
			var s Skill
			dec := yaml.NewDecoder(strings.NewReader(head))
			dec.KnownFields(true)
			if !ok || !strings.HasPrefix(head, "---\n") || dec.Decode(&s) != nil || !policy.Name(s.Name) || seen[s.Name] || s.Scope != "rule" && s.Scope != "fleet" || len(s.Initial) > 6 || len(s.Tools) > 16 {
				return nil, ErrSkill
			}
			s.Guide = strings.TrimSpace(body)
			if s.Guide == "" || len(s.Guide) > 4096 ||
				s.Scope == "rule" && !slices.Contains(s.Initial, "rule") ||
				s.Scope == "fleet" && (!slices.Contains(s.Initial, "nodes") || !slices.Contains(s.Initial, "drops")) {
				return nil, ErrSkill
			}
			for _, n := range s.Tools {
				if !policy.Name(n) {
					return nil, ErrSkill
				}
			}
			for _, n := range s.Initial {
				if !slices.Contains(s.Tools, n) {
					return nil, ErrSkill
				}
			}
			seen[s.Name] = true
			skills = append(skills, s)
		}
	}
	return skills, nil
}

func Select(all []Skill, scope, name, question string) (Skill, error) {
	best := -1
	var result Skill
	for _, s := range all {
		if s.Scope != scope {
			continue
		}
		if name != "" {
			if name == s.Name {
				return s, nil
			}
			continue
		}
		score := -1
		if s.Name == "diagnose" || s.Name == "fleet" {
			score = 0
		}
		for _, k := range s.Keywords {
			if k != "" && strings.Contains(strings.ToLower(question), strings.ToLower(k)) {
				score = max(score, len(k))
			}
		}
		if score > best {
			best = score
			result = s
		}
	}
	if best < 0 {
		return Skill{}, ErrSkill
	}
	return result, nil
}
