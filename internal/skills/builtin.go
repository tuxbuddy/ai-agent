package skills

// GetBuiltinSkills returns the compile-time built-in skills.
//
// Historically a handful of generic skills (skill-creator / code-reviewer /
// git-expert / debug-assistant) were hard-coded in this file. They are now
// shipped as real SKILL.md bundles under configs/<config_dir>/skills/
// (configs/tuxai_agent/skills/), installed by the RPM into
// /usr/share/<config_dir>/skills/ and loaded by the `system` tier of the
// skill loader (internal/skills/loader.go: LoadSystem).
//
// Keeping the function (returning an empty slice) preserves the public API
// and the LoadBuiltin wiring so callers don't have to branch on "is there a
// builtin tier at all?".
//
// If you need a skill to live inside the binary itself — e.g. for offline
// deployments where /usr/share cannot be written — re-add it here. Otherwise
// prefer adding a new directory under configs/<config_dir>/skills/<name>/.
func GetBuiltinSkills() []*Skill {
	return nil
}
