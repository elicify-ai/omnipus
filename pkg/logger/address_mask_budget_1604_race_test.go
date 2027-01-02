//go:build race

package logger

import "time"

// Race instrumentation raised the 2,000-case loop to 1.70 s and 1.08 s
// against 1 s. Use a stall ceiling here without relaxing the normal budget.
const addressNamedQueryMaskBudget1604 = 10 * time.Second

// The 200,000-byte fixture took 1.36 to 1.44 s with race instrumentation
// against a 2 s limit. Use a stall ceiling in the race build only.
const addressLargeInputMaskBudget1604 = 10 * time.Second
