//go:build !race

package logger

import "time"

// Keep the original one-second budget when the race detector is off.
const addressNamedQueryMaskBudget1604 = 1 * time.Second

const addressLargeInputMaskBudget1604 = 2 * time.Second
