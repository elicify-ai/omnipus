// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"container/list"
	"sync"
)

// officePDFCacheBytes is the converted-PDF cache budget per gateway (epic
// #2034, settled by the Chief Architect: 64 MiB, fixed in code, mirroring
// pageCacheBytes so the gateway's retained preview memory stays one reviewed
// number per cache).
const officePDFCacheBytes = 64 << 20

// officePDFEntry is one cached conversion, keyed by the SHA-256 of the SOURCE
// file. The key is never derived from the converted PDF: LibreOffice output
// differs between conversions of the same source (formulas recalculate on
// load), so an output key would never hit.
type officePDFEntry struct {
	key [32]byte
	pdf []byte
}

// officePDFCache is a byte-bounded least-recently-used in-memory cache of
// converted PDFs, in the style of pageCache. Nothing is written to disk. It is
// looked up only after the calling request authorized and read the source.
type officePDFCache struct {
	mu    sync.Mutex
	limit int
	used  int
	order *list.List
	items map[[32]byte]*list.Element
}

func newOfficePDFCache(limit int) *officePDFCache {
	return &officePDFCache{limit: limit, order: list.New(), items: map[[32]byte]*list.Element{}}
}

func (c *officePDFCache) get(k [32]byte) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[k]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	e, _ := el.Value.(*officePDFEntry)
	return e.pdf, true
}

// put stores pdf under k, evicting least-recently-used entries until the
// budget holds. An entry larger than the whole budget is never stored.
func (c *officePDFCache) put(k [32]byte, pdf []byte) {
	size := len(pdf)
	if size > c.limit {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[k]; ok {
		e, _ := el.Value.(*officePDFEntry)
		c.used -= len(e.pdf)
		e.pdf = pdf
		c.used += size
		c.order.MoveToFront(el)
	} else {
		c.items[k] = c.order.PushFront(&officePDFEntry{key: k, pdf: pdf})
		c.used += size
	}
	for c.used > c.limit {
		back := c.order.Back()
		if back == nil {
			break
		}
		e, _ := back.Value.(*officePDFEntry)
		c.order.Remove(back)
		delete(c.items, e.key)
		c.used -= len(e.pdf)
	}
}
