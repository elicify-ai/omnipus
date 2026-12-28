package images

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	openRouterModelsURL = "https://openrouter.ai/api/v1/images/models"

	modelListTimeLimit = 20 * time.Second
	maxModelListBytes  = 8 << 20 // about 90 times the list of December 2026

	// The longest id in the list of December 2026 has well under 100 bytes.
	maxModelIDBytes   = 200
	maxModelNameRunes = 100
)

// OpenRouterModels loads OpenRouter's live list of image models (FR-08). It
// needs no key and stores nothing. Models without a shape setting are left out.
// It returns an error instead of an empty list.
func OpenRouterModels(ctx context.Context, proxy string) ([]Model, error) {
	return openRouterModels(ctx, proxy, "", modelListTimeLimit)
}

// openRouterModels is OpenRouterModels with address and time limit
// exchangeable for tests, as in newCaller.
func openRouterModels(ctx context.Context, proxy, baseURL string, limit time.Duration) ([]Model, error) {
	address, err := atBase(openRouterModelsURL, baseURL)
	if err != nil {
		return nil, err
	}
	client, err := newHTTPClient(proxy)
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("image model list request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "omnipus")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("image model list not loaded: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("image model list not loaded: status %d", resp.StatusCode)
	}
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxModelListBytes+1))
	if err != nil {
		return nil, fmt.Errorf("image model list not loaded: %w", err)
	}
	if len(answer) > maxModelListBytes {
		return nil, errors.New("image model list not loaded: the answer is too large")
	}
	return parseOpenRouterModels(answer)
}

func parseOpenRouterModels(answer []byte) ([]Model, error) {
	var list struct {
		Data []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Architecture struct {
				InputModalities []string `json:"input_modalities"`
			} `json:"architecture"`
			SupportedParameters map[string]json.RawMessage `json:"supported_parameters"`
		} `json:"data"`
	}
	if err := json.Unmarshal(answer, &list); err != nil {
		return nil, fmt.Errorf("image model list not loaded: %w", err)
	}
	var models []Model
	for _, m := range list.Data {
		// Every request names a shape, so a model has to know that field.
		if _, hasShape := m.SupportedParameters["aspect_ratio"]; !hasShape || !usableModelID(m.ID) {
			continue
		}
		name := modelName(m.Name)
		if name == "" {
			name = m.ID
		}
		canChange := canChangeOpenRouter(m.SupportedParameters["input_references"], m.Architecture.InputModalities)
		models = append(models, Model{ID: m.ID, Name: name, CanChange: canChange})
	}
	if len(models) == 0 {
		return nil, errors.New("image model list not loaded: it names no usable model")
	}
	return models, nil
}

// usableModelID refuses an id that is empty, too long or holds a control
// character. Such an id is not shortened or cleaned: a changed id would name
// another model, or none.
func usableModelID(id string) bool {
	return id != "" && len(id) <= maxModelIDBytes && !strings.ContainsFunc(id, unicode.IsControl)
}

// modelName is the list's display name without control characters, cut to
// maxModelNameRunes.
func modelName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name))
	if r := []rune(name); len(r) > maxModelNameRunes {
		name = strings.TrimSpace(string(r[:maxModelNameRunes]))
	}
	return name
}

// canChangeOpenRouter returns nil where the list does not clearly say yes or no.
func canChangeOpenRouter(references json.RawMessage, inputModalities []string) *bool {
	var pictures struct {
		Max float64 `json:"max"`
	}
	if json.Unmarshal(references, &pictures) == nil && pictures.Max > 0 {
		return new(true)
	}
	if len(inputModalities) > 0 && !slices.Contains(inputModalities, "image") {
		return new(false)
	}
	return nil
}
