// Permission-rule wiring for the production confirmation pipeline.
//
// The confirmation handler's ConfirmationPolicy carries an optional
// *permissions.RuleEngine. When non-nil, Steps 2-4 of the bash
// permission pipeline (rule deny / allow / ask) consult it; when nil
// they silently no-op.
//
// Historically the production startup path did NOT instantiate a
// RuleEngine, so the user-facing settings.json was written by
// AsyncConfirmationHandler.persistBashAllowRule on every "[a]lways"
// click but never read back at startup — clicking [a]lways gave the
// user a one-session whitelist that quietly evaporated on the next
// run. WirePolicyRules closes that gap by:
//
//  1. Building a RuleEngine in the default mode.
//  2. Loading rules from BOTH the user-level settings file
//     (~/.<config_dir>/settings.json) and the per-project
//     <projectRoot>/.<project_config_dir>/settings.json.
//  3. Attaching the engine to the supplied policy so subsequent
//     decisions and AddRule writes (from persistBashAllowRule)
//     take effect immediately and live alongside the persisted
//     JSON entries.
//
// The function is best-effort: a missing settings file is not an
// error (LoadAndApplySettings already swallows ENOENT). A
// completely empty engine still produces a perfectly valid
// "rules-not-configured" pipeline — the only loss is that
// settings.json edits won't be honoured.

package agent

import (
	"github.com/tuxbuddy/tuxai-agent/internal/permissions"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

// WirePolicyRules attaches a populated *permissions.RuleEngine to the
// given policy and returns the engine so callers (e.g. tests) can
// introspect it. Both arguments may be empty:
//
//   - policy may be nil → the function is a no-op and returns nil.
//   - projectRoot may be "" → only user-level settings are loaded.
//
// Re-calling on the same policy replaces any previous engine.
//
// Returning the engine (rather than swallowing it) lets
// integration tests assert on the loaded rule set without reaching
// into ConfirmationPolicy internals.
func WirePolicyRules(policy *tools.ConfirmationPolicy, projectRoot string) *permissions.RuleEngine {
	if policy == nil {
		return nil
	}
	engine := permissions.NewRuleEngine(permissions.ModeDefault)
	// LoadAndApplySettings currently never returns a non-nil error
	// (file-not-found is treated as "no rules"). Future implementations
	// may surface JSON parse errors; we deliberately ignore those here
	// so a malformed user settings file cannot prevent the agent from
	// starting — the operator will see the parse failure in any audit
	// log and via the empty rule set, which is a louder signal than a
	// hard startup error.
	_ = permissions.LoadAndApplySettings(engine, projectRoot)
	policy.RuleEngine = engine
	return engine
}
