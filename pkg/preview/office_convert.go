// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// ConvertOutcome classifies a ConvertOffice call for the Library's office-PDF
// route (epic #2034), so the gateway can map it without reaching into this
// package's failure type.
type ConvertOutcome int

const (
	// ConvertOK means PDF holds the converted document.
	ConvertOK ConvertOutcome = iota
	// ConvertNotSetUp means the Office component is unavailable (missing,
	// damaged, unsafe, outside Omnipus's own folder or refused access).
	ConvertNotSetUp
	// ConvertTimedOut means the call deadline passed, including a wait for
	// the busy office slot.
	ConvertTimedOut
	// ConvertCancelled means the caller's context was cancelled (the client
	// went away).
	ConvertCancelled
	// ConvertFailed means the conversion itself failed.
	ConvertFailed
)

// The fixed person-facing sentences (spec §3.2). They never carry a path,
// a component reason or LibreOffice output; those go to Detail.
const (
	OfficeNotSetUpMessage = `Office preview is not set up. Re-run the Omnipus installer with the Office preview component, or register LibreOffice with "omnipus office register".`
	convertMsgTimedOut    = "The conversion to PDF took longer than the 120-second limit."
	convertMsgScratch     = "Omnipus could not prepare the conversion. Try again."
	convertMsgMemory      = "The conversion used too much memory."
	convertMsgGeneric     = "LibreOffice could not convert this file into a PDF."
)

// ConvertResult is the outcome of ConvertOffice.
type ConvertResult struct {
	Outcome ConvertOutcome
	// PDF is the converted document when Outcome is ConvertOK.
	PDF []byte
	// SafeMessage is the fixed sentence for the person ("" on success).
	SafeMessage string
	// Detail is the classified cause for the server log only; it can
	// contain paths and must never reach a response.
	Detail string
}

// ConvertOffice converts an authorized Office source (≤ MaxInputBytes) to PDF
// through the unchanged preview_document conversion path, stopping at the
// PDF: the Office component only (never the PDF renderer), the shared
// admission and the call scratch lifecycle. Converted PDFs are cached in
// memory keyed by the SHA-256 of the source; a cache hit takes no admission
// slot and starts nothing, but the component is still checked first so a
// cached PDF never hides a broken component.
//
// adm is an admission the caller already holds, or nil: then the wrapper
// takes Admit(ctx, true) itself after a cache miss and releases it. ctx's
// deadline bounds the slot wait and the conversion. Every outcome is in the
// result; the error is non-nil only for a call this wrapper does not serve
// (a non-Office extension).
func (s *Service) ConvertOffice(ctx context.Context, adm *Admission, data []byte, ext string) (*ConvertResult, error) {
	if !IsOffice(ext) {
		return nil, fmt.Errorf("preview: %q is not an Office extension", ext)
	}
	office, problem := s.officeComponent(nil)
	if problem != nil {
		return &ConvertResult{Outcome: ConvertNotSetUp, SafeMessage: OfficeNotSetUpMessage, Detail: problem.Message}, nil
	}
	key := sha256.Sum256(data)
	if pdf, ok := s.officePDFs.get(key); ok {
		return &ConvertResult{Outcome: ConvertOK, PDF: pdf}, nil
	}
	if adm == nil {
		taken, err := s.Admit(ctx, true)
		if err != nil {
			return classifyConvertFailure(ctx, err), nil
		}
		defer taken.Release()
		// Another call for the same bytes may have converted and cached
		// while this one waited for the slot: take that PDF instead of
		// converting again with what is left of the budget.
		if pdf, ok := s.officePDFs.get(key); ok {
			return &ConvertResult{Outcome: ConvertOK, PDF: pdf}, nil
		}
	}
	pdf, err := s.convertOffice(ctx, office, data, ext)
	if err != nil {
		return classifyConvertFailure(ctx, err), nil
	}
	s.officePDFs.put(key, pdf)
	return &ConvertResult{Outcome: ConvertOK, PDF: pdf}, nil
}

// convertOffice is Service.Preview's Office branch up to the PDF, with the
// same conversion and scratch lifecycle; the caller holds the admission.
func (s *Service) convertOffice(ctx context.Context, office *component.Component, data []byte, ext string) ([]byte, error) {
	c, err := newCall(s.cfg.Home, s.gatewayPID, s.gatewayStart)
	if err != nil {
		return nil, programFailure("conversion failed: scratch unavailable (" + err.Error() + ")")
	}
	defer c.finish()
	conv := officeConversion{
		self:       s.cfg.Self,
		executable: office.Executable,
		root:       office.Root,
		registry:   office.Registry,
		extraExes:  officeHelpers(office),
		call:       c,
	}
	converted, unconfined, convErr := conv.run(ctx, data, ext)
	c.noteUnconfined(unconfined)
	if convErr != nil {
		return nil, convErr
	}
	return converted, nil
}

// classifyConvertFailure maps a preview failure to the route's outcome:
// a component problem (failDocument from officeComponent) is not set up,
// a deadline is timed out, any other stop is cancelled, and a program
// failure is failed with the catalogue sentence. Conversion itself is not
// expected to produce failDocument; should one appear it is reported as not
// set up, like a component problem.
func classifyConvertFailure(ctx context.Context, err error) *ConvertResult {
	var f *failure
	if !errors.As(err, &f) {
		return &ConvertResult{Outcome: ConvertFailed, SafeMessage: convertMsgGeneric, Detail: err.Error()}
	}
	switch f.Kind {
	case failDocument:
		return &ConvertResult{Outcome: ConvertNotSetUp, SafeMessage: OfficeNotSetUpMessage, Detail: f.Message}
	case failStopped:
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &ConvertResult{Outcome: ConvertTimedOut, SafeMessage: convertMsgTimedOut, Detail: f.Message}
		}
		return &ConvertResult{Outcome: ConvertCancelled, Detail: f.Message}
	}
	msg := convertMsgGeneric
	switch {
	case strings.HasPrefix(f.Message, "conversion failed: scratch unavailable"):
		msg = convertMsgScratch
	case strings.HasPrefix(f.Message, "conversion failed: memory limit exceeded"):
		msg = convertMsgMemory
	}
	return &ConvertResult{Outcome: ConvertFailed, SafeMessage: msg, Detail: f.Message}
}
