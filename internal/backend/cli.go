package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Tr0sT/multica-declarative/internal/model"
)

const defaultTimeout = 2 * time.Minute

type Runner interface {
	Run(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error)
}

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	command := exec.CommandContext(ctx, name, args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

type CLI struct {
	Binary  string
	Timeout time.Duration
	Runner  Runner
}

func NewCLI(binary string) *CLI {
	return &CLI{Binary: binary, Timeout: defaultTimeout, Runner: ExecRunner{}}
}

func (c *CLI) ListSkills() ([]model.Skill, error) {
	var result []model.Skill
	if err := c.runJSON(&result, "skill", "list", "--output", "json"); err != nil {
		return nil, err
	}
	return result, nil
}
func (c *CLI) GetSkill(id string) (model.Skill, error) {
	var wire struct {
		ID          string  `json:"id"`
		Name        string  `json:"name"`
		Description string  `json:"description"`
		Content     *string `json:"content"`
		Files       *[]struct {
			ID      string  `json:"id"`
			Path    string  `json:"path"`
			Content *string `json:"content"`
		} `json:"files"`
	}
	if err := c.runJSON(&wire, "skill", "get", id, "--with-content", "--output", "json"); err != nil {
		return model.Skill{}, err
	}
	// Missing/null is not the same as an explicitly empty body or file list.
	// Fail closed even if a mismatched server ignores --with-content.
	if wire.Content == nil || wire.Files == nil {
		return model.Skill{}, fmt.Errorf("skill %q returned incomplete content despite --with-content; use a compatible Multica CLI/server", id)
	}
	v := model.Skill{ID: wire.ID, Name: wire.Name, Description: wire.Description, Content: *wire.Content}
	for _, file := range *wire.Files {
		if file.Content == nil {
			return model.Skill{}, fmt.Errorf("skill %q returned a file without content despite --with-content", id)
		}
		v.Files = append(v.Files, model.SkillFile{ID: file.ID, Path: file.Path, Content: *file.Content})
	}
	return v, nil
}
func (c *CLI) CreateSkill(in model.SkillInput) (model.Skill, error) {
	args := []string{"skill", "create", "--name", in.Name}
	if in.Description != "" {
		args = append(args, "--description", in.Description)
	}
	args = append(args, "--content-file", in.ContentFile, "--output", "json")
	var v model.Skill
	err := c.runJSON(&v, args...)
	return v, err
}
func (c *CLI) UpdateSkill(id string, in model.SkillInput) (model.Skill, error) {
	var v model.Skill
	err := c.runJSON(&v, "skill", "update", id, "--name", in.Name, "--description", in.Description, "--content-file", in.ContentFile, "--output", "json")
	return v, err
}
func (c *CLI) UpsertSkillFile(id string, in model.SkillFileInput) (model.SkillFile, error) {
	var v model.SkillFile
	err := c.runJSON(&v, "skill", "files", "upsert", id, "--path", in.Path, "--content-file", in.ContentFile, "--output", "json")
	return v, err
}
func (c *CLI) DeleteSkillFile(skillID, fileID string) error {
	return c.run("skill", "files", "delete", skillID, fileID)
}

func (c *CLI) ListAgents() ([]model.Agent, error) {
	var v []model.Agent
	if err := c.runJSON(&v, "agent", "list", "--include-archived", "--output", "json"); err != nil {
		return nil, err
	}
	for i := range v {
		normalizeAgent(&v[i])
	}
	return v, nil
}
func (c *CLI) GetAgent(id string) (model.Agent, error) {
	var v model.Agent
	err := c.runJSON(&v, "agent", "get", id, "--output", "json")
	normalizeAgent(&v)
	return v, err
}
func (c *CLI) ListAgentSkills(id string) ([]model.SkillSummary, error) {
	var v []model.SkillSummary
	if err := c.runJSON(&v, "agent", "skills", "list", id, "--output", "json"); err != nil {
		return nil, err
	}
	return v, nil
}
func (c *CLI) CreateAgent(in model.AgentInput) (model.Agent, error) {
	var v model.Agent
	args, err := c.agentArgs([]string{"agent", "create"}, in, false)
	if err != nil {
		return v, err
	}
	err = c.runJSON(&v, args...)
	normalizeAgent(&v)
	return v, err
}
func (c *CLI) UpdateAgent(id string, in model.AgentInput) (model.Agent, error) {
	var v model.Agent
	args, err := c.agentArgs([]string{"agent", "update", id}, in, true)
	if err != nil {
		return v, err
	}
	err = c.runJSON(&v, args...)
	normalizeAgent(&v)
	return v, err
}
func (c *CLI) SetAgentSkills(id string, ids []string) error {
	var raw json.RawMessage
	return c.runJSON(&raw, "agent", "skills", "set", id, "--skill-ids", strings.Join(ids, ","), "--output", "json")
}
func (c *CLI) ListRuntimes() ([]model.Runtime, error) {
	var v []model.Runtime
	if err := c.runJSON(&v, "runtime", "list", "--output", "json"); err != nil {
		return nil, err
	}
	return v, nil
}

func (c *CLI) GetAgentEnv(id string) (map[string]string, error) {
	// Newer CLIs mask even JSON output unless explicitly asked for values. Probe
	// the selected binary rather than its version: stable releases and forks can
	// expose different flags. Help is local and never reads the environment.
	help, err := c.execute("agent", "env", "get", "--help")
	if err != nil {
		return nil, fmt.Errorf("cannot inspect Multica agent env get capabilities; check the selected CLI")
	}
	showValues, recognized := agentEnvHelpCapabilities(string(help))
	if !recognized {
		return nil, fmt.Errorf("Multica agent env get returned unrecognized help; use a compatible CLI")
	}
	args := []string{"agent", "env", "get", id, "--output", "json"}
	if showValues {
		args = append(args, "--show-values")
	}
	data, err := c.execute(args...)
	if err != nil {
		// Never fall back to a masked read after an authorization/server failure.
		// Stderr and wrapped process errors can contain values from the response.
		return nil, fmt.Errorf("Multica agent environment read failed; check CLI/server compatibility, the selected profile and workspace permissions")
	}
	var raw struct {
		CustomEnv map[string]string `json:"custom_env"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("Multica agent environment read returned invalid JSON")
	}
	if raw.CustomEnv == nil {
		raw.CustomEnv = map[string]string{}
	}
	return raw.CustomEnv, nil
}

// Multica uses gh-style USAGE/FLAGS headings; other compatible builds may use
// Cobra's Usage:/Flags: headings. Only flag declarations count, not descriptions
// or examples that happen to mention --show-values.
func agentEnvHelpCapabilities(help string) (showValues, recognized bool) {
	section := ""
	usage, flags := false, false
	for _, line := range strings.Split(help, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			section = strings.ToUpper(strings.TrimSuffix(trimmed, ":"))
			if section == "FLAGS" {
				flags = true
			}
			continue
		}
		fields := strings.Fields(line)
		switch section {
		case "USAGE":
			if len(fields) >= 5 && strings.Join(fields[1:4], " ") == "agent env get" && fields[4] == "<agent-id>" {
				usage = true
			}
		case "FLAGS":
			if fields[0] == "--show-values" {
				showValues = true
			}
		}
	}
	return showValues, usage && flags
}

func (c *CLI) SetAgentEnv(id, file string) error {
	var raw json.RawMessage
	return c.runJSON(&raw, "agent", "env", "set", id, "--custom-env-file", file, "--output", "json")
}
func (c *CLI) ArchiveAgent(id string) error {
	var raw json.RawMessage
	return c.runJSON(&raw, "agent", "archive", id, "--output", "json")
}
func (c *CLI) RestoreAgent(id string) error {
	var raw json.RawMessage
	return c.runJSON(&raw, "agent", "restore", id, "--output", "json")
}

func (c *CLI) ListSquads() ([]model.Squad, error) {
	var v []model.Squad
	if err := c.runJSON(&v, "squad", "list", "--output", "json"); err != nil {
		return nil, err
	}
	return v, nil
}
func (c *CLI) GetSquad(id string) (model.Squad, error) {
	var v model.Squad
	err := c.runJSON(&v, "squad", "get", id, "--output", "json")
	return v, err
}
func (c *CLI) CreateSquad(in model.SquadInput) (model.Squad, error) {
	args := []string{"squad", "create", "--name", in.Name, "--leader", in.LeaderID}
	if in.Description != "" {
		args = append(args, "--description", in.Description)
	}
	args = append(args, "--output", "json")
	var v model.Squad
	err := c.runJSON(&v, args...)
	return v, err
}
func (c *CLI) UpdateSquad(id string, in model.SquadInput, fields []string) (model.Squad, error) {
	args := []string{"squad", "update", id}
	for _, f := range fields {
		switch f {
		case "name":
			args = append(args, "--name", in.Name)
		case "description":
			args = append(args, "--description", in.Description)
		case "instructions":
			args = append(args, "--instructions", in.Instructions)
		case "leader":
			args = append(args, "--leader", in.LeaderID)
		}
	}
	args = append(args, "--output", "json")
	var v model.Squad
	err := c.runJSON(&v, args...)
	return v, err
}
func (c *CLI) ListSquadMembers(id string) ([]model.SquadMember, error) {
	var v []model.SquadMember
	if err := c.runJSON(&v, "squad", "member", "list", id, "--output", "json"); err != nil {
		return nil, err
	}
	return v, nil
}
func (c *CLI) AddSquadMember(id string, m model.SquadMember) error {
	var raw json.RawMessage
	return c.runJSON(&raw, "squad", "member", "add", id, "--member-id", m.MemberID, "--type", m.MemberType, "--role", m.Role, "--output", "json")
}
func (c *CLI) SetSquadMemberRole(id string, m model.SquadMember) error {
	var raw json.RawMessage
	return c.runJSON(&raw, "squad", "member", "set-role", id, "--member-id", m.MemberID, "--member-type", m.MemberType, "--role", m.Role, "--output", "json")
}
func (c *CLI) RemoveSquadMember(id string, m model.SquadMember) error {
	return c.run("squad", "member", "remove", id, "--member-id", m.MemberID, "--type", m.MemberType, "--output", "json")
}

func (c *CLI) agentArgs(prefix []string, in model.AgentInput, includeClears bool) ([]string, error) {
	args := append([]string{}, prefix...)
	args = append(args, "--name", in.Name)
	// Existing unbound agents may be edited without sending an invalid empty UUID.
	// Creation still requires a runtime, as enforced by the official CLI.
	if in.RuntimeID != "" || !includeClears {
		args = append(args, "--runtime-id", in.RuntimeID)
	}
	if in.ServiceTier != nil {
		args = append(args, "--service-tier", *in.ServiceTier)
	}
	if includeClears || in.Description != "" {
		args = append(args, "--description", in.Description)
	}
	if includeClears || in.Instructions != "" {
		args = append(args, "--instructions", in.Instructions)
	}
	if includeClears || in.Model != "" {
		args = append(args, "--model", in.Model)
	}
	if includeClears || in.ThinkingLevel != "" {
		args = append(args, "--thinking-level", in.ThinkingLevel)
	}
	if !in.WithoutSecrets && (includeClears || len(in.CustomArgs) > 0) {
		v := in.CustomArgs
		if v == nil {
			v = []string{}
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("encode custom arguments: %w", err)
		}
		args = append(args, "--custom-args", string(b))
	}
	if !in.WithoutSecrets {
		v := in.RuntimeConfig
		if v == nil {
			v = map[string]any{}
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("encode runtime config: %w", err)
		}
		args = append(args, "--runtime-config", string(b))
	}
	if !in.WithoutSecrets && in.ManageMCPConfig {
		args = append(args, "--mcp-config-file", in.MCPConfigFile)
	}
	mode := in.PermissionMode
	if mode == "" {
		mode = "private"
	}
	args = append(args, "--max-concurrent-tasks", strconv.Itoa(in.MaxConcurrentTasks), "--permission-mode", mode)
	if mode == "public_to" {
		for _, target := range in.InvocationTargets {
			switch target.TargetType {
			case "workspace":
				args = append(args, "--public-to-workspace")
			case "member":
				if target.TargetID != nil {
					args = append(args, "--public-to-member", *target.TargetID)
				}
			}
		}
	}
	args = append(args, "--output", "json")
	return args, nil
}

func (c *CLI) runJSON(target any, args ...string) error {
	stdout, err := c.execute(args...)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(stdout)) == 0 {
		return fmt.Errorf("%s returned empty output", c.command(args))
	}
	if err := json.Unmarshal(stdout, target); err != nil {
		return fmt.Errorf("%s returned invalid JSON: %w", c.command(args), err)
	}
	return nil
}
func (c *CLI) run(args ...string) error { _, err := c.execute(args...); return err }
func (c *CLI) execute(args ...string) ([]byte, error) {
	binary := c.binary()
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	runner := c.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	stdout, stderr, err := runner.Run(ctx, binary, args...)
	if err == nil {
		return stdout, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("%s timed out after %s", c.command(args), timeout)
	}
	message := c.command(args) + " failed"
	if text := strings.TrimSpace(string(stderr)); text != "" {
		if usesSecretFile(args) {
			message += ":\n<stderr redacted because the command used a secret file>"
		} else {
			message += ":\n" + redactSensitiveValues(text, args)
		}
	}
	return nil, fmt.Errorf("%s: %w", message, redactedError{err: err, args: args})
}

func (c *CLI) binary() string {
	if c.Binary != "" {
		return c.Binary
	}
	return "multica"
}

func (c *CLI) command(args []string) string {
	redacted := append([]string(nil), args...)
	for index := 0; index < len(redacted)-1; index++ {
		if isSensitiveFlag(redacted[index]) {
			redacted[index+1] = "<redacted>"
			index++
		}
	}
	return strings.Join(append([]string{c.binary()}, redacted...), " ")
}

func isSensitiveFlag(value string) bool {
	return value == "--custom-args" || value == "--runtime-config"
}

func usesSecretFile(args []string) bool {
	for _, value := range args {
		if value == "--custom-env-file" || value == "--mcp-config-file" {
			return true
		}
	}
	return false
}

func redactSensitiveValues(value string, args []string) string {
	secrets := []string{}
	for index := 0; index < len(args)-1; index++ {
		if isSensitiveFlag(args[index]) && args[index+1] != "" {
			secrets = append(secrets, args[index+1])
			index++
		}
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	for _, secret := range secrets {
		value = strings.ReplaceAll(value, secret, "<redacted>")
	}
	return value
}

type redactedError struct {
	err  error
	args []string
}

func (e redactedError) Error() string {
	if usesSecretFile(e.args) {
		return "command failed with secret-bearing input"
	}
	return redactSensitiveValues(e.err.Error(), e.args)
}
func (e redactedError) Unwrap() error { return e.err }
func normalizeAgent(v *model.Agent) {
	if v.PermissionMode == "" {
		v.PermissionMode = "private"
	}
	if v.MaxConcurrentTasks == 0 {
		v.MaxConcurrentTasks = 1
	}
	if v.CustomArgs == nil {
		v.CustomArgs = []string{}
	}
	if v.RuntimeConfig == nil {
		v.RuntimeConfig = map[string]any{}
	}
	if v.InvocationTargets == nil {
		v.InvocationTargets = []model.InvocationTarget{}
	}
	if v.DisabledRuntimeSkills == nil {
		v.DisabledRuntimeSkills = []model.DisabledRuntimeSkill{}
	}
	if v.ComposioToolkitAllowlist == nil {
		v.ComposioToolkitAllowlist = []string{}
	}
}

func (c *CLI) ListWorkspaceMCPServers() ([]model.WorkspaceMCPServer, error) {
	var servers []model.WorkspaceMCPServer
	err := c.runJSON(&servers, "workspace", "mcp", "list", "--output", "json")
	return servers, err
}
