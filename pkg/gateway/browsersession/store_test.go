// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browsersession_test

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
)

func TestPrepareSignIn_MintsDistinctSecretsAndBindsDigests(t *testing.T) {
	store := browsersession.New(t.TempDir(), browsersession.Hooks{})
	var issued [2]struct {
		id, secret string
		digest     [sha256.Size]byte
	}
	for i := range issued {
		var pending *browsersession.Pending
		require.NoError(t, store.Do("sign-in", "", func(tx *browsersession.Tx) error {
			p, err := tx.PrepareSignIn("account", "Browser", "desktop")
			if err != nil {
				return err
			}
			p.Commit()
			pending = p
			return nil
		}), "mint %d must succeed", i+1)

		id, secret, ok := strings.Cut(pending.Cookie, ".")
		require.True(t, ok, "mint %d must produce an id and a secret", i+1)
		require.Len(t, secret, 43, "mint %d must produce a 43-character secret", i+1)
		decoded, err := base64.RawURLEncoding.Strict().DecodeString(secret)
		require.NoError(t, err, "mint %d must use unpadded base64url", i+1)
		require.Len(t, decoded, 32, "mint %d must encode 32 secret bytes", i+1)
		require.Equal(t, id, pending.Entry().ID, "mint %d must bind the cookie to its entry", i+1)
		require.Equal(t, sha256.Sum256([]byte(secret)), pending.Entry().Hash,
			"mint %d must store the exact digest of its own secret", i+1)
		issued[i].id, issued[i].secret, issued[i].digest = id, secret, pending.Entry().Hash
	}
	require.NotEqual(t, issued[0].secret, issued[1].secret, "two mints must produce different secrets")
	require.NotEqual(t, issued[0].digest, issued[1].digest, "the two stored digests must differ")

	for i, own := range issued {
		entry, result := store.Authenticate(own.id + "." + own.secret)
		require.Equal(t, browsersession.AuthOK, result, "mint %d must authenticate with its own secret", i+1)
		require.NotNil(t, entry)
		require.Equal(t, own.id, entry.ID, "mint %d must resolve to its own entry", i+1)

		other := issued[1-i]
		entry, result = store.Authenticate(own.id + "." + other.secret)
		require.Equal(t, browsersession.AuthNone, result, "mint %d must refuse the other mint's secret", i+1)
		require.Nil(t, entry, "mint %d must not resolve to an entry with the other secret", i+1)
	}
}
