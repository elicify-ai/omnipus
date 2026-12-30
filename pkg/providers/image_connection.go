package providers

import (
	"errors"
	"strings"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/auth"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

// ImageStores returns the present config and key store. It is asked when the
// connection is built and again right before sending, so neither may be a copy
// kept from an earlier call.
type ImageStores func() (*config.Config, *credentials.Store)

// NewImageCaller returns the connection create_image sends its one request
// through, for the provider of the image setting. It follows the rules of
// ImageProviderFacts: only a row the user set up counts, and a key comes from
// the key store only, never from the process environment. A provider with a
// sign-in is called with that sign-in only, never with a stored key.
//
// recheck is the last check of the caller (the stored facts). The connection
// runs it right before sending and then reads config and key store once more:
// the request goes out only if the connection it was built for is still the
// stored one (FR-16). No error from here carries a key or a token.
func NewImageCaller(
	provider string, maxPictureBytes int64, stores ImageStores, recheck func() error,
) (images.Caller, error) {
	if stores == nil || recheck == nil {
		return nil, errors.New("image connection: stores and recheck are required")
	}
	cfg, store := stores()
	built, failure := imageSendingRow(cfg, store, provider)
	if failure != nil {
		return nil, failure
	}

	used := &imageSignInUsed{}
	conn := images.Connection{
		Provider:        provider,
		Proxy:           built.proxy,
		MaxPictureBytes: maxPictureBytes,
	}
	if built.signIn {
		oauthCfg, ok := imageSignInConfig(provider)
		if !ok {
			return nil, images.NewError(images.CaseSignedOut, 0, "")
		}
		// One call returns token and account from one read of the key store.
		// The connection notes whose token it is: the last check compares it
		// with the stored sign-in.
		source := NewStoreOAuthTokenSource(provider, store, oauthCfg)
		conn.SignIn = func() (string, string, error) {
			token, accountID, err := source()
			used.note(accountID, err == nil)
			return token, accountID, err
		}
	} else {
		conn.APIKey = built.key
	}
	conn.Recheck = func() error {
		if err := recheck(); err != nil {
			return err
		}
		nowCfg, nowStore := stores()
		now, nowFailure := imageSendingRow(nowCfg, nowStore, provider)
		switch {
		case nowFailure != nil:
			return nowFailure // never a nil *images.Error inside a non-nil error
		case now != built || nowStore != store:
			// Another key, a sign-in instead of a key, another proxy or
			// another key store: the request would go out as someone the
			// stored data no longer names.
			return images.NewError(images.CaseSignedOut, 0, "")
		}
		if accountID, signedIn := used.read(); signedIn && !imageSignInStillOf(provider, nowStore, accountID) {
			// Signed out, or signed in as someone else, since the token was
			// read: the request would go out as the earlier account.
			return images.NewError(images.CaseSignedOut, 0, "")
		}
		return nil
	}
	return images.NewCaller(conn)
}

// imageSignInUsed is the account of the token one request is about to send.
// A Caller serves one request; the lock only keeps a shared use from racing.
type imageSignInUsed struct {
	mu        sync.Mutex
	accountID string
	signedIn  bool // the sign-in gave a token
}

func (u *imageSignInUsed) note(accountID string, signedIn bool) {
	u.mu.Lock()
	u.accountID, u.signedIn = accountID, signedIn
	u.mu.Unlock()
}

func (u *imageSignInUsed) read() (accountID string, signedIn bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.accountID, u.signedIn
}

// imageSignInStillOf reports whether the stored sign-in of provider is still
// the one of accountID. Only the account is compared, so a token that was
// merely renewed is the same sign-in, and an account that is empty on both
// sides is the same one. A sign-in that is gone or cannot be read is not. The
// account id goes into no log line.
func imageSignInStillOf(provider string, store *credentials.Store, accountID string) bool {
	if store == nil {
		return false
	}
	cred, err := PeekStoreOAuthCred(provider, store)
	return err == nil && cred != nil && cred.AccountID == accountID
}

// imageSending is what one row gives a connection. Comparable, so that the
// last check can tell whether the stored connection is still the same.
type imageSending struct {
	signIn bool
	key    string // empty with a sign-in
	proxy  string
}

// imageSendingRow picks the row the request is sent with: the first row of the
// provider that imageRowConnected counts as connected. The refusal names the
// same three cases as images.SettingState, in its order.
func imageSendingRow(cfg *config.Config, store *credentials.Store, provider string) (imageSending, *images.Error) {
	facts := ImageProviderFacts(cfg, store, provider)
	switch {
	case !facts.Configured:
		return imageSending{}, images.NewError(images.CaseProviderRemoved, 0, "")
	case !facts.Connected:
		return imageSending{}, images.NewError(images.CaseSignedOut, 0, "")
	case facts.OwnAddress:
		return imageSending{}, images.NewError(images.CaseOwnAddress, 0, "")
	}
	_, signInProvider := imageSignInConfig(provider)
	for _, row := range cfg.Providers {
		if row.IsSeedTemplateRow() || row.IsVirtual() || strings.TrimSpace(row.Provider) != provider {
			continue
		}
		sending := imageSending{signIn: row.AuthMethod == config.AuthMethodSignIn, proxy: row.Proxy}
		if sending.signIn != signInProvider {
			continue // a sign-in provider is never called with a stored key, nor the reverse
		}
		if !imageRowConnected(row, store, provider) {
			continue
		}
		if !sending.signIn {
			key, err := store.Get(row.APIKeyRef)
			if err != nil || strings.TrimSpace(key) == "" {
				continue // removed since imageRowConnected read it
			}
			sending.key = key
		}
		return sending, nil
	}
	return imageSending{}, images.NewError(images.CaseSignedOut, 0, "")
}

// imageSignInConfig returns the sign-in settings of an image provider that is
// called with a sign-in, with the refresh bounded as for a chat turn.
func imageSignInConfig(provider string) (auth.OAuthProviderConfig, bool) {
	if provider != "openai-chatgpt" {
		return auth.OAuthProviderConfig{}, false
	}
	oauthCfg := auth.OpenAIOAuthConfig()
	oauthCfg.Timeout = agentOAuthRefreshTimeout
	return oauthCfg, true
}
