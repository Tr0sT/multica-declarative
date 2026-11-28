package backend

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The official CLI's leafHelpTemplate uses gh-style headings, not Cobra's
// default template. Keep this fixture shaped like the real command's help.
const agentEnvHelp = `Print an agent's custom_env as a JSON map

USAGE
  multica agent env get <agent-id> [flags]

FLAGS
      --output string   Output format: json or table (default "json")

INHERITED FLAGS
  --help   Show help for command

LEARN MORE
  Use multica <command> <subcommand> --help for more information about a command.
`

func agentEnvHelpWithFlag(flag string) string {
	return strings.Replace(agentEnvHelp, "\nINHERITED FLAGS", "      "+flag+"\n\nINHERITED FLAGS", 1)
}

type agentEnvRunner struct {
	help, output, stderr string
	helpErr, readErr     error
	calls                [][]string
}

func (r *agentEnvRunner) Run(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
	r.calls = append(r.calls, append([]string(nil), args...))
	if slices.Contains(args, "--help") {
		return []byte(r.help), []byte(r.stderr), r.helpErr
	}
	return []byte(r.output), []byte(r.stderr), r.readErr
}

func TestGetAgentEnvUsesSelectedCLICapabilities(t *testing.T) {
	for _, tc := range []struct {
		name, help string
		reveal     bool
	}{
		{"legacy", agentEnvHelp, false},
		{"modern", agentEnvHelpWithFlag("--show-values     Print values in cleartext"), true},
		{"cobra-headings", strings.NewReplacer("USAGE", "Usage:", "FLAGS", "Flags:").Replace(agentEnvHelpWithFlag("--show-values   reveal")), true},
		{"description-only", "A newer CLI supports --show-values.\n" + agentEnvHelp, false},
		{"example-only", agentEnvHelp + "\nEXAMPLES\n  --show-values   reveal\n", false},
		{"similarly-named-flag", agentEnvHelpWithFlag("--show-values-file string   File path"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &agentEnvRunner{help: tc.help, output: `{"custom_env":{"TOKEN":"synthetic-secret","EMPTY":"","LITERAL":"****"}}`}
			cli := (&CLI{Binary: "selected-multica", Runner: r}).WithScope("profile-a", "workspace-a")
			env, err := cli.GetAgentEnv("agent-a")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(env, map[string]string{"TOKEN": "synthetic-secret", "EMPTY": "", "LITERAL": "****"}) {
				t.Fatal("environment values were not preserved exactly")
			}
			prefix := []string{"--profile", "profile-a", "--workspace-id", "workspace-a"}
			wantHelp := append(slices.Clone(prefix), "agent", "env", "get", "--help")
			wantRead := append(slices.Clone(prefix), "agent", "env", "get", "agent-a", "--output", "json")
			if tc.reveal {
				wantRead = append(wantRead, "--show-values")
			}
			if !reflect.DeepEqual(r.calls, [][]string{wantHelp, wantRead}) {
				t.Fatalf("unexpected scoped command sequence: %v", r.calls)
			}
			if strings.Contains(strings.Join(r.calls[1], " "), "synthetic-secret") {
				t.Fatal("a secret reached command arguments")
			}
		})
	}
}

func TestGetAgentEnvFailsClosedWithoutLeakingDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name        string
		runner      agentEnvRunner
		wantCalls   int
		wantMessage string
	}{
		{"probe-failure", agentEnvRunner{helpErr: errors.New("synthetic-secret"), stderr: "synthetic-secret"}, 1, "cannot inspect"},
		{"empty-help", agentEnvRunner{}, 1, "unrecognized help"},
		{"wrong-command-help", agentEnvRunner{help: strings.Replace(agentEnvHelp, "agent env get", "agent get", 1)}, 1, "unrecognized help"},
		{"missing-flags-section", agentEnvRunner{help: "USAGE\n  multica agent env get <agent-id> [flags]\n"}, 1, "unrecognized help"},
		{"modern-permission-failure", agentEnvRunner{help: agentEnvHelpWithFlag("--show-values   reveal"), readErr: errors.New("synthetic-secret"), stderr: "HTTP 403 synthetic-secret"}, 2, "environment read failed"},
		{"modern-flag-failure", agentEnvRunner{help: agentEnvHelpWithFlag("--show-values   reveal"), readErr: errors.New("unknown flag: --show-values")}, 2, "environment read failed"},
		{"legacy-server-failure", agentEnvRunner{help: agentEnvHelp, readErr: errors.New("synthetic-secret"), stderr: "HTTP 500 synthetic-secret"}, 2, "environment read failed"},
		{"malformed-json", agentEnvRunner{help: agentEnvHelp, output: `{"custom_env":{"TOKEN":"synthetic-secret"}`}, 2, "invalid JSON"},
		{"invalid-value-type", agentEnvRunner{help: agentEnvHelp, output: `{"custom_env":{"TOKEN":{"synthetic-secret":true}}}`}, 2, "invalid JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &tc.runner
			env, err := (&CLI{Runner: r}).GetAgentEnv("agent-a")
			if err == nil || env != nil || !strings.Contains(err.Error(), tc.wantMessage) {
				t.Fatalf("expected a closed failure: env=%v err=%v", env, err)
			}
			if strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatal("diagnostics exposed a secret")
			}
			if len(r.calls) != tc.wantCalls {
				t.Fatalf("failure caused an unsafe fallback: %v", r.calls)
			}
		})
	}
}

func TestGetAgentEnvAllowsEmptyEnvironment(t *testing.T) {
	for _, output := range []string{`{"custom_env":{}}`, `{"custom_env":null}`} {
		r := &agentEnvRunner{help: agentEnvHelp, output: output}
		env, err := (&CLI{Runner: r}).GetAgentEnv("agent-a")
		if err != nil || env == nil || len(env) != 0 {
			t.Fatalf("empty environment was not normalized: env=%v err=%v", env, err)
		}
	}
}
