package browser

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// jsonResult marshals v to JSON and returns a SilentResult.
func jsonResult(v any) *tools.ToolResult {
	data, err := json.Marshal(v)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser: failed to marshal result: %s", err))
	}
	return tools.SilentResult(string(data))
}

// Compile-time interface checks
var (
	_ tools.Tool = (*NavigateTool)(nil)
	_ tools.Tool = (*ClickTool)(nil)
	_ tools.Tool = (*TypeTool)(nil)
	_ tools.Tool = (*ScreenshotTool)(nil)
	_ tools.Tool = (*GetTextTool)(nil)
	_ tools.Tool = (*WaitTool)(nil)
	_ tools.Tool = (*EvaluateTool)(nil)
)

// Ensure logger import is used
var _ = logger.WarnCF

// ---------------------------------------------------------------------------
// small shared helpers
// ---------------------------------------------------------------------------

// quoteAll renders a list for an error message: "Alpha", "Beta".
func quoteAll(v []string) string {
	out := make([]string, 0, len(v))
	for _, s := range v {
		out = append(out, fmt.Sprintf("%q", s))
	}
	return strings.Join(out, ", ")
}

// Compile-time interface checks — the same guard the other browser tools carry.
var (
	_ tools.Tool = (*SelectOptionTool)(nil)
	_ tools.Tool = (*PressKeyTool)(nil)
	_ tools.Tool = (*HoverTool)(nil)
	_ tools.Tool = (*UploadFileTool)(nil)
)
