package tools

import (
	"maps"
	"strings"
)

// WithACPModeEnv returns p with the acp_mode_env pairs of the starting mode
// over its Env. Env is copied, never written in place, so the
// loaded profile stays as it was. A pair with no "=" is skipped.
func (p Profile) WithACPModeEnv(mode string) Profile {
	pairs := p.ACPModeEnv[mode]
	if len(pairs) == 0 {
		return p
	}
	env := make(map[string]string, len(p.Env)+len(pairs))
	maps.Copy(env, p.Env)
	for _, kv := range pairs {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			env[k] = v
		}
	}
	p.Env = env
	return p
}
