// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"container/list"
	"sync"
)

// pageCacheBytes is the rendered-page cache budget per gateway (AD-6).
const pageCacheBytes = 64 << 20

// cacheKey is AD-9's key: content digest, page, render settings and the
// renderer identity. On the PDF path the digest is the rendered PDF's and the
// renderer is the pdfium build + protocol version; on the Chrome Office path
// the digest is the Office file's and the renderer is the installed Office
// renderer's generation (officeRendererID). It is looked up only after the
// calling request authorized and read the source.
type cacheKey struct {
	source   [32]byte
	page     int
	settings string
	renderer string
}

type cacheEntry struct {
	key  cacheKey
	page Page
	// office is set for a Chrome Office page (putOffice): the whole page
	// result, not only its picture (AD-9, #2054 ruling D4).
	office *officePageFacts
}

// officePageFacts is what a Chrome Office render says about the document
// besides the picture: a cache hit must give the same result as the render.
type officePageFacts struct {
	pageCount   int
	approximate bool
	// note is this page's model line (Excel sheet area), "" for none.
	note string
}

// size is what an entry counts against the cache budget.
func (e *cacheEntry) size() int {
	n := len(e.page.PNG)
	if e.office != nil {
		n += len(e.office.note)
	}
	return n
}

// pageCache is a byte-bounded least-recently-used cache of rendered pages.
type pageCache struct {
	mu    sync.Mutex
	limit int
	used  int
	order *list.List
	items map[cacheKey]*list.Element
}

func newPageCache(limit int) *pageCache {
	return &pageCache{limit: limit, order: list.New(), items: map[cacheKey]*list.Element{}}
}

func (c *pageCache) get(k cacheKey) (Page, bool) {
	e, ok := c.lookup(k)
	if !ok {
		return Page{}, false
	}
	return e.page, true
}

// getOffice returns a Chrome Office page result stored by putOffice. An
// entry stored without its document facts is not one.
func (c *pageCache) getOffice(k cacheKey) (Page, officePageFacts, bool) {
	e, ok := c.lookup(k)
	if !ok || e.office == nil {
		return Page{}, officePageFacts{}, false
	}
	return e.page, *e.office, true
}

func (c *pageCache) lookup(k cacheKey) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[k]
	if !ok {
		return cacheEntry{}, false
	}
	c.order.MoveToFront(el)
	e, _ := el.Value.(*cacheEntry)
	return *e, true
}

func (c *pageCache) put(k cacheKey, p Page) { c.store(&cacheEntry{key: k, page: p}) }

// putOffice stores one Chrome Office page with its document facts.
func (c *pageCache) putOffice(k cacheKey, p Page, facts officePageFacts) {
	c.store(&cacheEntry{key: k, page: p, office: &facts})
}

func (c *pageCache) store(entry *cacheEntry) {
	size := entry.size()
	if size > c.limit {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[entry.key]; ok {
		e, _ := el.Value.(*cacheEntry)
		c.used -= e.size()
		el.Value = entry
		c.used += size
		c.order.MoveToFront(el)
	} else {
		c.items[entry.key] = c.order.PushFront(entry)
		c.used += size
	}
	for c.used > c.limit {
		back := c.order.Back()
		if back == nil {
			break
		}
		e, _ := back.Value.(*cacheEntry)
		c.order.Remove(back)
		delete(c.items, e.key)
		c.used -= e.size()
	}
}
