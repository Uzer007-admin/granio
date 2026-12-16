//go:build (windows || linux) && !wasm && !test_web_driver

package glfw

import "time"

// Состояние проверки системных эффектов хранится только на платформах с такой проверкой.
type visualPolicyState struct {
	policyNext time.Time
	lastPolicy windowVisualPolicy
}
