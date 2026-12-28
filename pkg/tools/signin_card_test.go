package tools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The code of a sign-in card is not in any text made from the answer.
func TestSignInAnswer_CodeIsInNoText(t *testing.T) {
	answer := NewSignInAnswer(SignInAnswered, time.Minute, "481516")
	if answer.Code() != "481516" {
		t.Fatalf("Code() = %q", answer.Code())
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	formats := []string{"%v", "%+v", "%#v", "%s", "%q"}
	texts := make([]string, 0, 1+3*len(formats))
	texts = append(texts, string(raw))
	for _, format := range formats {
		texts = append(texts, fmt.Sprintf(format, answer), fmt.Sprintf(format, &answer),
			fmt.Sprintf(format, []SignInAnswer{answer}))
	}
	for _, text := range texts {
		if strings.Contains(text, "481516") {
			t.Errorf("the code is in %q", text)
		}
	}
}
