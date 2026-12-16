//go:build (!windows && !linux) || wasm || test_web_driver

package glfw

import "time"

type visualPolicyState struct{ policyNext time.Time }
