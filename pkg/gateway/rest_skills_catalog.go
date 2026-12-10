// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Catalog downloads for POST /skills/install and /skills/install/review
// (#2051 round 4, Chief Architect ruling of 6 Dec 2026 08:58Z, call 1): the
// screen names the publisher it showed (owner_handle); the server downloads
// exactly that publisher's skill and never picks one or retries on its own.
// A catalog failure gets a catalog answer; the storage text stays for real
// local failures only.

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/elicify-ai/omnipus/pkg/skills"
)

// Error codes of catalog failures (contracts/openapi.yaml, /skills/install
// and /skills/install/review).
const (
	codeSkillPublisherAmbiguous = "SKILL_PUBLISHER_AMBIGUOUS"
	codeSkillCatalogFailed      = "SKILL_CATALOG_FAILED"
)

// errOwnerScopeUnsupported: owner_handle was sent but the configured
// registry cannot scope a download to one publisher.
var errOwnerScopeUnsupported = errors.New("registry does not support owner-scoped installs")

const ownerScopeUnsupportedText = "This skill catalog does not support choosing a publisher. Install the skill without one."

// downloadCatalogSkill stages slug into stageDir: owner-scoped when the
// request named a publisher (the same path the install_skill tool uses,
// skills.OwnerScopedRegistry), else the plain download.
func (a *restAPI) downloadCatalogSkill(r *http.Request, slug, owner, version, stageDir string) (*skills.InstallResult, error) {
	if owner == "" {
		return a.skillRegistry.DownloadAndInstall(r.Context(), slug, version, stageDir)
	}
	scoped, ok := a.skillRegistry.(skills.OwnerScopedRegistry)
	if !ok {
		return nil, errOwnerScopeUnsupported
	}
	return scoped.DownloadAndInstallForOwner(r.Context(), slug, owner, version, stageDir)
}

// writeCatalogFailure answers a catalog-side download failure: 409 for a
// name several publishers use, 422 for a checksum mismatch, 502 with the
// catalog's reason for everything else.
func writeCatalogFailure(w http.ResponseWriter, slug string, ce *skills.CatalogError) {
	switch {
	case errors.Is(ce, skills.ErrAmbiguousSlug):
		jsonErrCode(w, http.StatusConflict, fmt.Sprintf(
			"Several publishers in the skill catalog use the name %q. Choose the skill from the catalog search results, which name its publisher, and try again. Nothing was installed.",
			slug), codeSkillPublisherAmbiguous)
	case errors.Is(ce, skills.ErrCatalogChecksum):
		jsonErr(w, http.StatusUnprocessableEntity, "The downloaded skill does not match the catalog's checksum. Nothing was installed.")
	default:
		jsonErrCode(w, http.StatusBadGateway, catalogFailureText(ce), codeSkillCatalogFailed)
	}
}

// catalogFailureText names the side that failed and quotes the catalog's own
// words when it sent any.
func catalogFailureText(ce *skills.CatalogError) string {
	switch {
	case ce.TooLarge:
		return "The skill package from the catalog is larger than the download limit. Nothing was installed. Choose another skill."
	case ce.Answered && ce.Message != "":
		return fmt.Sprintf("The skill catalog answered with an error: %q. Nothing was installed. Try again later.", ce.Message)
	case ce.Answered:
		return "The skill catalog answered with an error and gave no reason. Nothing was installed. Try again later."
	case ce.Message != "":
		return fmt.Sprintf("The skill catalog could not be reached: %s. Nothing was installed. Check the network connection and try again.", ce.Message)
	default:
		return "The skill catalog could not be reached. Nothing was installed. Check the network connection and try again."
	}
}
