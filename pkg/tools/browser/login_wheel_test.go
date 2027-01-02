package browser

import (
	"github.com/elicify-ai/omnipus/pkg/credentials"
)

// askedStoreResolver reports every look into the login store.
type askedStoreResolver struct {
	*j5LoginResolver
	asked chan struct{}
	err   error
}

func (r *askedStoreResolver) LoginStore() (*credentials.Store, bool, error) {
	r.asked <- struct{}{}
	return r.store, true, r.err
}

var _ LoginAccess = (*askedStoreResolver)(nil)
