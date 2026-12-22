package wizard

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/plugins"
)

// Run guides the operator through each configured plugin's AuthSpec and writes
// entered credentials to the environment store.
func Run(in io.Reader, out io.Writer, reg *plugins.Registry, env *config.EnvStore, columnOrder []string) error {
	if reg == nil {
		return fmt.Errorf("plugin registry is nil")
	}
	if env == nil {
		return fmt.Errorf("environment store is nil")
	}

	scanner := bufio.NewScanner(in)
	updates := make(map[string]string)

	for _, plugin := range reg.Ordered(columnOrder) {
		spec := plugin.AuthSpec()
		if strings.TrimSpace(spec.EnvKey) == "" {
			continue
		}

		fmt.Fprintf(out, "\n%s - %s\n", plugin.DisplayName(), plugin.Description())
		if plugin.IsConfigured(env.Get) {
			fmt.Fprintln(out, "Status: Configured")
		} else {
			fmt.Fprintln(out, "Status: Not configured")
		}

		if strings.TrimSpace(spec.Summary) != "" {
			fmt.Fprintf(out, "Summary: %s\n", spec.Summary)
		}
		if strings.TrimSpace(spec.TokenURL) != "" {
			fmt.Fprintf(out, "Direct link: %s", spec.TokenURL)
			if strings.TrimSpace(spec.TokenURLLabel) != "" {
				fmt.Fprintf(out, " (%s)", spec.TokenURLLabel)
			}
			fmt.Fprintln(out)
		}
		if len(spec.Scopes) > 0 {
			fmt.Fprintf(out, "Required scopes: %s\n", strings.Join(spec.Scopes, ", "))
		} else {
			fmt.Fprintln(out, "Required scopes: None")
		}

		if len(spec.Steps) > 0 {
			fmt.Fprintln(out, "Setup:")
			for i, step := range spec.Steps {
				fmt.Fprintf(out, "  %d. %s\n", i+1, step)
			}
		}

		promptValue(scanner, out, spec.EnvKey, "Primary token", spec.TokenPlaceholder, env.Get(spec.EnvKey), updates)
		for _, field := range spec.AdditionalFields {
			if strings.TrimSpace(field.EnvKey) == "" {
				continue
			}
			label := field.Label
			if strings.TrimSpace(label) == "" {
				label = field.EnvKey
			}
			promptValue(scanner, out, field.EnvKey, label, field.Placeholder, env.Get(field.EnvKey), updates)
			if strings.TrimSpace(field.HelpText) != "" {
				fmt.Fprintf(out, "  %s\n", field.HelpText)
			}
		}
	}

	if err := env.SetMany(updates); err != nil {
		return fmt.Errorf("save guided authentication: %w", err)
	}

	fmt.Fprintln(out, "\nConfigured plugins:")
	configured := make([]string, 0)
	for _, plugin := range reg.List() {
		spec := plugin.AuthSpec()
		if strings.TrimSpace(spec.EnvKey) == "" {
			continue
		}
		if plugin.IsConfigured(env.Get) {
			configured = append(configured, plugin.DisplayName())
		}
	}
	if len(configured) == 0 {
		fmt.Fprintln(out, "  None")
	} else {
		for _, name := range configured {
			fmt.Fprintf(out, "  %s\n", name)
		}
	}

	return nil
}

func promptValue(scanner *bufio.Scanner, out io.Writer, envKey, label, placeholder, current string, updates map[string]string) {
	current = strings.TrimSpace(current)
	fmt.Fprintf(out, "  %s (%s)", label, envKey)
	if current != "" {
		fmt.Fprint(out, " [current: ********]")
	}
	if strings.TrimSpace(placeholder) != "" {
		fmt.Fprintf(out, " [e.g. %s]", placeholder)
	}
	fmt.Fprint(out, ": ")

	if !scanner.Scan() {
		return
	}
	value := strings.TrimSpace(scanner.Text())
	if value != "" {
		updates[envKey] = value
	}
}
