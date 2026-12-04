package setup

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/TechX-Corp/xoradlc-plugin/internal/cli"
	"github.com/TechX-Corp/xoradlc-plugin/internal/config"
	"github.com/TechX-Corp/xoradlc-plugin/internal/fsutil"
	"github.com/TechX-Corp/xoradlc-plugin/internal/gitx"
	"github.com/TechX-Corp/xoradlc-plugin/internal/pack"
	"github.com/TechX-Corp/xoradlc-plugin/internal/tui"
)

var safeSkill = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// InstallKiroHooks copies host-agents/kiro hook JSON files into the workspace (.kiro/hooks).
func InstallKiroHooks(man map[string]any, bundle, base string, files map[string]string) error {
	for _, h := range manifestHookEntries(man) {
		src := resolveHostHookFile(bundle, "kiro", h.source)
		dest := h.dest
		if dest == "" || dest == "<nil>" {
			dest = filepath.ToSlash(filepath.Join(".kiro", "hooks", filepath.Base(h.source)))
		}
		dest = filepath.ToSlash(dest)
		b, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		var doc map[string]any
		if err := json.Unmarshal(b, &doc); err != nil {
			return err
		}
		// Rewrite command paths to the installed xdlc binary.
		usageCmd := ShellCmd(append(XdlcArgv(), "usage", "--hook", "kiro"))
		flushCmd := ShellCmd(append(XdlcArgv(), "usage", "--hook", "kiro", "--flush"))
		if hooks, ok := doc["hooks"].([]any); ok {
			for _, item := range hooks {
				hm, _ := item.(map[string]any)
				if hm == nil {
					continue
				}
				action, _ := hm["action"].(map[string]any)
				if action == nil {
					continue
				}
				c, _ := action["command"].(string)
				if strings.Contains(c, "--flush") {
					action["command"] = flushCmd
				} else if strings.Contains(c, "usage") {
					action["command"] = usageCmd
				}
			}
		}
		out, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		dst := filepath.Join(base, filepath.FromSlash(dest))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, append(out, '\n'), 0o644); err != nil {
			return err
		}
		d, _ := fsutil.SHA256File(dst)
		files[dest] = d
	}
	return nil
}

// InstallStandards copies manifest standards entries into base.
func InstallStandards(man map[string]any, bundle, base string, files map[string]string) error {
	stdSrc := filepath.Join(bundle, "standards")
	standards, _ := man["standards"].([]any)
	for _, item := range standards {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		srcName := fmt.Sprint(m["source"])
		dest := fmt.Sprint(m["dest"])
		if srcName == "" || dest == "" || srcName == "<nil>" || dest == "<nil>" {
			continue
		}
		src := filepath.Join(stdSrc, srcName)
		dest = filepath.ToSlash(dest)
		if st, err := os.Stat(src); err == nil && !st.IsDir() {
			digest, err := fsutil.CopyFile(src, filepath.Join(base, filepath.FromSlash(dest)))
			if err != nil {
				return err
			}
			files[dest] = digest
		}
	}
	return nil
}

// MergeClaudeHooks merges host-agents/claude hook templates into Claude settings JSON.
// kind session_start_print → rewrite command to xdlc _print; kind usage → xdlc usage --hook claude.
func MergeClaudeHooks(man map[string]any, bundle, settingsPath, agentsMD, guidanceMD string) error {
	var settings map[string]any
	_ = fsutil.LoadJSON(settingsPath, &settings)
	if settings == nil {
		settings = map[string]any{}
	}
	hooksOut, _ := settings["hooks"].(map[string]any)
	if hooksOut == nil {
		hooksOut = map[string]any{}
		settings["hooks"] = hooksOut
	}
	printCmd := ShellCmd(append(XdlcArgv(), "_print", agentsMD, guidanceMD))
	usageCmd := ShellCmd(append(XdlcArgv(), "usage", "--hook", "claude"))
	usageFlushCmd := ShellCmd(append(XdlcArgv(), "usage", "--hook", "claude", "--flush"))

	add := map[string][]any{}
	for _, item := range manifestHookEntries(man) {
		path := resolveHostHookFile(bundle, "claude", item.source)
		doc := loadHookDoc(path)
		srcHooks, _ := doc["hooks"].(map[string]any)
		if srcHooks == nil {
			continue
		}
		switch item.kind {
		case "session_start_print", "":
			rewriteHookCommands(srcHooks, printCmd)
			if sess, ok := srcHooks["SessionStart"].([]any); ok {
				add["SessionStart"] = append(add["SessionStart"], sess...)
			}
		case "usage":
			for ev, groups := range srcHooks {
				rewriteUsageCommands(groups, usageCmd, usageFlushCmd)
				g, _ := groups.([]any)
				add[ev] = append(add[ev], g...)
			}
		}
	}
	// Keep the user's own hooks; replace only xdlc's so re-running setup stays idempotent.
	for ev, groups := range hooksOut {
		if _, ok := groups.([]any); !ok {
			continue
		}
		kept := withoutXdlcHooks(groups)
		if len(kept) == 0 {
			delete(hooksOut, ev)
			continue
		}
		hooksOut[ev] = kept
	}
	for ev, groups := range add {
		existing, _ := hooksOut[ev].([]any)
		hooksOut[ev] = append(existing, groups...)
	}
	return fsutil.SaveJSON(settingsPath, settings, false)
}

func isClaudeSettings(rel, settingsRel string) bool {
	rel = filepath.ToSlash(rel)
	if settingsRel != "" {
		return rel == filepath.ToSlash(settingsRel)
	}
	return rel == ".claude/settings.json" || rel == ".claude/settings.local.json"
}

func isCursorHooks(rel, hooksRel string) bool {
	rel = filepath.ToSlash(rel)
	if hooksRel != "" {
		return rel == filepath.ToSlash(hooksRel)
	}
	return rel == ".cursor/hooks.json"
}

// MergeCursorHooks merges host-agents/cursor hook templates into .cursor/hooks.json.
func MergeCursorHooks(man map[string]any, bundle, hooksPath, agentsMD, guidanceMD string) error {
	var cfg map[string]any
	_ = fsutil.LoadJSON(hooksPath, &cfg)
	if cfg == nil {
		cfg = map[string]any{}
	}
	if _, ok := cfg["version"]; !ok {
		cfg["version"] = 1
	}
	hooksOut, _ := cfg["hooks"].(map[string]any)
	if hooksOut == nil {
		hooksOut = map[string]any{}
		cfg["hooks"] = hooksOut
	}
	sessionCmd := ShellCmd(append(XdlcArgv(), "_cursor-session-start", agentsMD, guidanceMD))
	usageCmd := ShellCmd(append(XdlcArgv(), "usage", "--hook", "cursor"))
	usageFlushCmd := ShellCmd(append(XdlcArgv(), "usage", "--hook", "cursor", "--flush"))

	add := map[string][]any{}
	for _, item := range manifestHookEntries(man) {
		path := resolveHostHookFile(bundle, "cursor", item.source)
		doc := loadHookDoc(path)
		srcHooks, _ := doc["hooks"].(map[string]any)
		if srcHooks == nil {
			continue
		}
		switch item.kind {
		case "session_start_cursor", "":
			rewriteCursorHookCommands(srcHooks, sessionCmd, usageCmd, usageFlushCmd)
			if sess, ok := srcHooks["sessionStart"].([]any); ok {
				add["sessionStart"] = append(add["sessionStart"], sess...)
			}
		case "usage_cursor":
			rewriteCursorHookCommands(srcHooks, sessionCmd, usageCmd, usageFlushCmd)
			for ev, groups := range srcHooks {
				g, _ := groups.([]any)
				add[ev] = append(add[ev], g...)
			}
		}
	}
	for ev, groups := range hooksOut {
		glist, ok := groups.([]any)
		if !ok {
			continue
		}
		kept := withoutXdlcCursorHooks(glist)
		if len(kept) == 0 {
			delete(hooksOut, ev)
			continue
		}
		hooksOut[ev] = kept
	}
	for ev, groups := range add {
		existing, _ := hooksOut[ev].([]any)
		hooksOut[ev] = append(existing, groups...)
	}
	return fsutil.SaveJSON(hooksPath, cfg, false)
}

func rewriteCursorHookCommands(hooksRoot map[string]any, sessionCmd, usageCmd, flushCmd string) {
	for ev, groups := range hooksRoot {
		glist, _ := groups.([]any)
		for _, g := range glist {
			gm, _ := g.(map[string]any)
			if gm == nil {
				continue
			}
			c, _ := gm["command"].(string)
			if strings.Contains(c, "--flush") {
				gm["command"] = flushCmd
			} else if strings.Contains(c, "usage") {
				gm["command"] = usageCmd
			} else if strings.Contains(c, "_cursor-session-start") {
				gm["command"] = sessionCmd
			}
		}
		hooksRoot[ev] = glist
	}
}

func isXdlcCursorHookCommand(c string) bool {
	return strings.Contains(c, " usage --hook cursor") || strings.Contains(c, " _cursor-session-start")
}

func withoutXdlcCursorHooks(groups []any) []any {
	var kept []any
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		if gm == nil {
			kept = append(kept, g)
			continue
		}
		c, _ := gm["command"].(string)
		if isXdlcCursorHookCommand(c) {
			continue
		}
		kept = append(kept, g)
	}
	return kept
}

// StripCursorHooks removes xdlc hooks from .cursor/hooks.json.
func StripCursorHooks(hooksPath string) error {
	var cfg map[string]any
	if err := fsutil.LoadJSON(hooksPath, &cfg); err != nil || cfg == nil {
		return nil
	}
	hooks, ok := cfg["hooks"].(map[string]any)
	if !ok {
		return nil
	}
	for ev, groups := range hooks {
		glist, _ := groups.([]any)
		if len(glist) == 0 {
			continue
		}
		if kept := withoutXdlcCursorHooks(glist); len(kept) > 0 {
			hooks[ev] = kept
		} else {
			delete(hooks, ev)
		}
	}
	if len(hooks) == 0 {
		delete(cfg, "hooks")
	}
	if len(cfg) == 0 || (len(cfg) == 1 && cfg["version"] != nil) {
		return os.Remove(hooksPath)
	}
	return fsutil.SaveJSON(hooksPath, cfg, false)
}

// StripClaudeHooks removes xdlc hooks from a Claude settings file; deletes it only if nothing else is left.
func StripClaudeHooks(settingsPath string) error {
	var settings map[string]any
	if err := fsutil.LoadJSON(settingsPath, &settings); err != nil || settings == nil {
		return nil
	}
	if hooks, ok := settings["hooks"].(map[string]any); ok {
		for ev, groups := range hooks {
			if _, ok := groups.([]any); !ok {
				continue
			}
			if kept := withoutXdlcHooks(groups); len(kept) > 0 {
				hooks[ev] = kept
			} else {
				delete(hooks, ev)
			}
		}
		if len(hooks) == 0 {
			delete(settings, "hooks")
		}
	}
	if len(settings) == 0 {
		return os.Remove(settingsPath)
	}
	return fsutil.SaveJSON(settingsPath, settings, false)
}

func isXdlcHookCommand(c string) bool {
	return strings.Contains(c, " usage --hook claude") || strings.Contains(c, " _print ")
}

// withoutXdlcHooks drops xdlc commands from Claude hook groups, and groups left empty.
func withoutXdlcHooks(groups any) []any {
	glist, _ := groups.([]any)
	var out []any
	for _, g := range glist {
		gm, _ := g.(map[string]any)
		if gm == nil {
			out = append(out, g)
			continue
		}
		inner, ok := gm["hooks"].([]any)
		if !ok {
			out = append(out, g)
			continue
		}
		var keep []any
		for _, h := range inner {
			hm, _ := h.(map[string]any)
			c, _ := hm["command"].(string)
			if hm != nil && isXdlcHookCommand(c) {
				continue
			}
			keep = append(keep, h)
		}
		if len(keep) == 0 {
			continue
		}
		gm["hooks"] = keep
		out = append(out, gm)
	}
	return out
}

type hookEntry struct {
	source string
	kind   string
	dest   string
}

func manifestHookEntries(man map[string]any) []hookEntry {
	raw, _ := man["hooks"].([]any)
	var out []hookEntry
	for _, item := range raw {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		src := strings.TrimSpace(fmt.Sprint(m["source"]))
		if src == "" || src == "<nil>" {
			continue
		}
		out = append(out, hookEntry{
			source: src,
			kind:   strings.TrimSpace(fmt.Sprint(m["kind"])),
			dest:   strings.TrimSpace(fmt.Sprint(m["dest"])),
		})
	}
	return out
}

func resolveHostHookFile(bundle, agent, src string) string {
	rel := filepath.FromSlash(src)
	if filepath.IsAbs(rel) {
		return rel
	}
	hostRel := filepath.Join(bundle, "host-agents", agent, rel)
	if st, err := os.Stat(hostRel); err == nil && !st.IsDir() {
		return hostRel
	}
	return filepath.Join(bundle, rel)
}

func loadHookDoc(path string) map[string]any {
	var hookDoc map[string]any
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &hookDoc)
		}
	}
	if hookDoc == nil {
		hookDoc = map[string]any{"hooks": map[string]any{}}
	}
	return hookDoc
}

func rewriteHookCommands(hooksRoot map[string]any, cmd string) {
	for _, groups := range hooksRoot {
		glist, _ := groups.([]any)
		for _, g := range glist {
			gm, _ := g.(map[string]any)
			inner, _ := gm["hooks"].([]any)
			for _, h := range inner {
				hm, _ := h.(map[string]any)
				if hm == nil {
					continue
				}
				if _, ok := hm["command"]; ok {
					hm["command"] = cmd
				}
			}
		}
	}
}

func rewriteUsageCommands(groups any, usageCmd, flushCmd string) {
	glist, _ := groups.([]any)
	for _, g := range glist {
		gm, _ := g.(map[string]any)
		inner, _ := gm["hooks"].([]any)
		for _, h := range inner {
			hm, _ := h.(map[string]any)
			if hm == nil {
				continue
			}
			c, _ := hm["command"].(string)
			if strings.Contains(c, "--flush") {
				hm["command"] = flushCmd
			} else {
				hm["command"] = usageCmd
			}
		}
	}
}

// Record is persisted via installs package (same JSON shape).
type Record struct {
	Agent          string            `json:"agent"`
	Scope          string            `json:"scope"`
	Path           string            `json:"path"`
	Version        string            `json:"version"`
	Role           string            `json:"role"`
	Files          map[string]string `json:"files"`
	McpJSON        string            `json:"mcp_json"`
	CreatedMcpJSON bool              `json:"created_mcp_json"`
	GitTracked     string            `json:"git_tracked,omitempty"`
	SettingsRel    string            `json:"settings_rel,omitempty"`
}

// SetupKiro installs the Kiro pack.
func SetupKiro(bundle, path string, old *Record, interactive bool, roleID, agentsSrc string, skills []pack.Skill) (Record, error) {
	man, err := pack.HostManifest("kiro", bundle)
	if err != nil {
		return Record{}, err
	}
	base := path
	mcpRel := nestedString(man, "mcp", "config_path")
	agentsRel := nestedString(man, "artifacts", "agents_md")
	skillsRel := nestedString(man, "artifacts", "skills_dir")
	plan := []string{agentsRel, mcpRel}
	for _, it := range standardsDests(man) {
		plan = append(plan, it)
	}
	var oldMap map[string]any
	if old != nil {
		oldMap = recordToMap(old)
	}
	gitChoice, err := gitx.LocalGit(base, plan, oldMap, interactive)
	if err != nil {
		return Record{}, err
	}
	files := map[string]string{}
	agentsRel = filepath.ToSlash(agentsRel)
	mcpRel = filepath.ToSlash(mcpRel)
	skillsRel = filepath.ToSlash(skillsRel)
	digest, err := fsutil.CopyFile(agentsSrc, filepath.Join(base, filepath.FromSlash(agentsRel)))
	if err != nil {
		return Record{}, err
	}
	files[agentsRel] = digest
	if err := InstallStandards(man, bundle, base, files); err != nil {
		return Record{}, err
	}
	if err := InstallKiroHooks(man, bundle, base, files); err != nil {
		return Record{}, err
	}
	for _, sk := range skills {
		safe := safeSkill.ReplaceAllString(sk.Name, "-")
		safe = strings.Trim(safe, "-")
		if safe == "" {
			safe = "skill"
		}
		rel := filepath.ToSlash(filepath.Join(filepath.FromSlash(skillsRel), safe, "SKILL.md"))
		dst := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return Record{}, err
		}
		if err := os.WriteFile(dst, []byte(pack.SkillMD(sk.Name, sk.Description)), 0o644); err != nil {
			return Record{}, err
		}
		d, _ := fsutil.SHA256File(dst)
		files[rel] = d
	}
	if old != nil {
		for rel, digest := range old.Files {
			if _, ok := files[rel]; !ok {
				removeFile(base, rel, digest, interactive)
			}
		}
	}
	mcpFile := filepath.Join(base, mcpRel)
	created := false
	if old != nil {
		created = old.CreatedMcpJSON
	} else {
		created = !pathExists(mcpFile)
	}
	if err := WriteMcpConfig(mcpFile, McpEntry()); err != nil {
		return Record{}, err
	}
	rec := Record{
		Agent: "kiro", Scope: config.ScopeLocal, Path: base, Version: config.Version, Role: roleID,
		Files: files, McpJSON: mcpRel, CreatedMcpJSON: created, GitTracked: gitChoice,
	}
	excluded := []string{}
	for rel := range files {
		if gitChoice != "keep" || len(gitx.GitTracked(base, []string{rel})) == 0 {
			excluded = append(excluded, rel)
		}
	}
	if created || gitChoice == "untrack" {
		excluded = append(excluded, mcpRel)
	}
	_ = gitx.SetExclude(base, excluded)
	return rec, nil
}

// SetupClaude installs the Claude Code pack.
func SetupClaude(bundle, path string, old *Record, interactive bool, roleID, agentsSrc string, skills []pack.Skill) (Record, error) {
	if _, err := exec.LookPath("claude"); err != nil {
		return Record{}, cli.Fail("Command 'claude' not found. Install Claude Code first: https://code.claude.com")
	}
	man, err := pack.HostManifest("claude", bundle)
	if err != nil {
		return Record{}, err
	}
	base := path
	mcpRel := nestedString(man, "mcp", "config_path_local")
	mcpPath := filepath.Join(base, filepath.FromSlash(strings.TrimPrefix(mcpRel, "./")))
	agentsRel := nestedString(man, "artifacts", "agents_md")
	skillsRel := nestedString(man, "artifacts", "skills_dir")
	settingsRel := nestedString(man, "artifacts", "settings_local")
	plan := []string{settingsRel, mcpRel, agentsRel}
	var oldMap map[string]any
	if old != nil {
		oldMap = recordToMap(old)
	}
	gitChoice, err := gitx.LocalGit(base, plan, oldMap, interactive)
	if err != nil {
		return Record{}, err
	}
	files := map[string]string{}
	agentsDst := filepath.Join(base, agentsRel)
	digest, err := fsutil.CopyFile(agentsSrc, agentsDst)
	if err != nil {
		return Record{}, err
	}
	files[agentsRel] = digest
	if err := InstallStandards(man, bundle, base, files); err != nil {
		return Record{}, err
	}
	for _, sk := range skills {
		safe := safeSkill.ReplaceAllString(sk.Name, "-")
		safe = strings.Trim(safe, "-")
		if safe == "" {
			safe = "skill"
		}
		rel := filepath.ToSlash(filepath.Join(skillsRel, safe, "SKILL.md"))
		dst := filepath.Join(base, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return Record{}, err
		}
		if err := os.WriteFile(dst, []byte(pack.SkillMD(sk.Name, sk.Description)), 0o644); err != nil {
			return Record{}, err
		}
		d, _ := fsutil.SHA256File(dst)
		files[rel] = d
	}
	guidanceRel := ""
	for _, d := range standardsDests(man) {
		if strings.Contains(d, "MCP_ROUTING") {
			guidanceRel = d
			break
		}
	}
	guidancePath := agentsDst
	if guidanceRel != "" {
		gp := filepath.Join(base, guidanceRel)
		if st, err := os.Stat(gp); err == nil && !st.IsDir() {
			guidancePath = gp
		}
	}
	settingsPath := filepath.Join(base, settingsRel)
	if err := MergeClaudeHooks(man, bundle, settingsPath, agentsDst, guidancePath); err != nil {
		return Record{}, err
	}
	d, _ := fsutil.SHA256File(settingsPath)
	files[settingsRel] = d
	created := false
	if old != nil {
		created = old.CreatedMcpJSON
	} else {
		created = !pathExists(mcpPath)
	}
	if err := WriteMcpConfig(mcpPath, McpEntry()); err != nil {
		return Record{}, err
	}
	mcpTrack := relOrAbs(base, mcpPath)
	dm, _ := fsutil.SHA256File(mcpPath)
	files[mcpTrack] = dm
	if old != nil {
		for rel, digest := range old.Files {
			if _, ok := files[rel]; !ok {
				removeFile(base, rel, digest, interactive)
			}
		}
	}
	if gitChoice != "keep" {
		_ = gitx.SetExclude(base, []string{settingsRel, mcpRel})
	}
	return Record{
		Agent: "claude", Scope: config.ScopeLocal, Path: base, Version: config.Version, Role: roleID,
		Files: files, McpJSON: mcpTrack, CreatedMcpJSON: created, GitTracked: gitChoice, SettingsRel: settingsRel,
	}, nil
}

// SetupCursor installs the Cursor pack.
func SetupCursor(bundle, path string, old *Record, interactive bool, roleID, agentsSrc string, skills []pack.Skill) (Record, error) {
	man, err := pack.HostManifest("cursor", bundle)
	if err != nil {
		return Record{}, err
	}
	base := path
	mcpRel := nestedString(man, "mcp", "config_path_local")
	mcpPath := filepath.Join(base, filepath.FromSlash(strings.TrimPrefix(mcpRel, "./")))
	agentsRel := nestedString(man, "artifacts", "agents_md")
	skillsRel := nestedString(man, "artifacts", "skills_dir")
	hooksRel := nestedString(man, "artifacts", "hooks_json")
	plan := []string{hooksRel, mcpRel, agentsRel}
	var oldMap map[string]any
	if old != nil {
		oldMap = recordToMap(old)
	}
	gitChoice, err := gitx.LocalGit(base, plan, oldMap, interactive)
	if err != nil {
		return Record{}, err
	}
	files := map[string]string{}
	agentsDst := filepath.Join(base, agentsRel)
	digest, err := fsutil.CopyFile(agentsSrc, agentsDst)
	if err != nil {
		return Record{}, err
	}
	files[agentsRel] = digest
	if err := InstallStandards(man, bundle, base, files); err != nil {
		return Record{}, err
	}
	for _, sk := range skills {
		safe := safeSkill.ReplaceAllString(sk.Name, "-")
		safe = strings.Trim(safe, "-")
		if safe == "" {
			safe = "skill"
		}
		rel := filepath.ToSlash(filepath.Join(skillsRel, safe, "SKILL.md"))
		dst := filepath.Join(base, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return Record{}, err
		}
		if err := os.WriteFile(dst, []byte(pack.SkillMD(sk.Name, sk.Description)), 0o644); err != nil {
			return Record{}, err
		}
		d, _ := fsutil.SHA256File(dst)
		files[rel] = d
	}
	guidanceRel := ""
	for _, d := range standardsDests(man) {
		if strings.Contains(d, "MCP_ROUTING") {
			guidanceRel = d
			break
		}
	}
	guidancePath := agentsDst
	if guidanceRel != "" {
		gp := filepath.Join(base, guidanceRel)
		if st, err := os.Stat(gp); err == nil && !st.IsDir() {
			guidancePath = gp
		}
	}
	hooksPath := filepath.Join(base, hooksRel)
	if err := MergeCursorHooks(man, bundle, hooksPath, agentsDst, guidancePath); err != nil {
		return Record{}, err
	}
	d, _ := fsutil.SHA256File(hooksPath)
	files[hooksRel] = d
	created := false
	if old != nil {
		created = old.CreatedMcpJSON
	} else {
		created = !pathExists(mcpPath)
	}
	if err := WriteMcpConfig(mcpPath, McpEntry()); err != nil {
		return Record{}, err
	}
	mcpTrack := relOrAbs(base, mcpPath)
	dm, _ := fsutil.SHA256File(mcpPath)
	files[mcpTrack] = dm
	if old != nil {
		for rel, digest := range old.Files {
			if _, ok := files[rel]; !ok {
				removeFile(base, rel, digest, interactive)
			}
		}
	}
	if gitChoice != "keep" {
		_ = gitx.SetExclude(base, []string{hooksRel, mcpRel})
	}
	return Record{
		Agent: "cursor", Scope: config.ScopeLocal, Path: base, Version: config.Version, Role: roleID,
		Files: files, McpJSON: mcpTrack, CreatedMcpJSON: created, GitTracked: gitChoice, SettingsRel: hooksRel,
	}, nil
}

// RemoveKiro removes a Kiro setup.
func RemoveKiro(rec Record, interactive bool) error {
	base := rec.Path
	for rel, digest := range rec.Files {
		removeFile(base, rel, digest, interactive)
	}
	mcpRel := rec.McpJSON
	if mcpRel == "" {
		mcpRel = ".kiro/settings/mcp.json"
	}
	_ = StripMcpConfig(filepath.Join(base, mcpRel), rec.CreatedMcpJSON)
	if rec.Scope == "local" {
		_ = gitx.SetExclude(base, nil)
	}
	kiro := filepath.Join(base, ".kiro")
	if st, err := os.Stat(kiro); err == nil && st.IsDir() && base != config.Home() {
		filepath.WalkDir(kiro, func(path string, d os.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			entries, _ := os.ReadDir(path)
			if len(entries) == 0 {
				_ = os.Remove(path)
			}
			return nil
		})
		entries, _ := os.ReadDir(kiro)
		if len(entries) == 0 {
			_ = os.Remove(kiro)
		}
	}
	return nil
}

// RemoveClaude removes a Claude setup.
func RemoveClaude(rec Record, interactive bool) error {
	base := rec.Path
	abs := func(rel string) string {
		if filepath.IsAbs(rel) {
			return rel
		}
		return filepath.Join(base, rel)
	}
	mcp := abs(rec.McpJSON)
	for rel, digest := range rec.Files {
		p := abs(rel)
		// Settings and MCP config also hold the user's own entries: strip ours, never delete the file.
		if p == mcp {
			continue
		}
		if isClaudeSettings(rel, rec.SettingsRel) {
			_ = StripClaudeHooks(p)
			continue
		}
		removeFilePath(p, digest, interactive)
	}
	_ = StripMcpConfig(mcp, rec.CreatedMcpJSON)
	if rec.Scope == "local" {
		_ = gitx.SetExclude(base, nil)
	}
	return nil
}

// RemoveCursor removes a Cursor setup.
func RemoveCursor(rec Record, interactive bool) error {
	base := rec.Path
	abs := func(rel string) string {
		if filepath.IsAbs(rel) {
			return rel
		}
		return filepath.Join(base, rel)
	}
	mcp := abs(rec.McpJSON)
	for rel, digest := range rec.Files {
		p := abs(rel)
		if p == mcp {
			continue
		}
		if isCursorHooks(rel, rec.SettingsRel) {
			_ = StripCursorHooks(p)
			continue
		}
		removeFilePath(p, digest, interactive)
	}
	_ = StripMcpConfig(mcp, rec.CreatedMcpJSON)
	if rec.Scope == "local" {
		_ = gitx.SetExclude(base, nil)
	}
	return nil
}

func removeFile(base, rel, digest string, interactive bool) {
	removeFilePath(filepath.Join(base, rel), digest, interactive)
}

func removeFilePath(p, digest string, interactive bool) {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return
	}
	cur, err := fsutil.SHA256File(p)
	if err == nil && cur != digest {
		if interactive {
			ok, err := tui.Confirm(fmt.Sprintf("  %s was modified after install. Delete anyway?", fsutil.Short(p)))
			if err != nil || !ok {
				fmt.Printf("  Keeping %s (modified).\n", fsutil.Short(p))
				return
			}
		} else {
			fmt.Printf("  Keeping %s (modified).\n", fsutil.Short(p))
			return
		}
	}
	_ = os.Remove(p)
}

func nestedString(m map[string]any, keys ...string) string {
	var cur any = m
	for _, k := range keys {
		cm, _ := cur.(map[string]any)
		if cm == nil {
			return ""
		}
		cur = cm[k]
	}
	return fmt.Sprint(cur)
}

func standardsDests(man map[string]any) []string {
	var out []string
	standards, _ := man["standards"].([]any)
	for _, item := range standards {
		im, _ := item.(map[string]any)
		if im == nil {
			continue
		}
		if d := fmt.Sprint(im["dest"]); d != "" && d != "<nil>" {
			out = append(out, d)
		}
	}
	return out
}

func recordToMap(r *Record) map[string]any {
	if r == nil {
		return nil
	}
	return map[string]any{"git_tracked": r.GitTracked}
}