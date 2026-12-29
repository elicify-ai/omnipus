package images

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/testseam"
)

const (
	// requestTimeLimit covers the whole picture request, the answer's content
	// included, but not the sign-in refresh before it (FR-15).
	requestTimeLimit = 660 * time.Second

	// extraAnswerBytes is the room in an answer for fields that are dropped,
	// beside the encoded picture (FR-22).
	extraAnswerBytes = 16 << 20

	// maxErrorAnswerBytes is the most that is read of an error answer.
	maxErrorAnswerBytes = 1 << 20

	// maxTokens is the largest token number that counts as reported (FR-17).
	maxTokens = 1_000_000_000
)

const logComponent = "images"

// Connection says which provider is called and as whom.
type Connection struct {
	Provider string // the provider id
	APIKey   string // for a connection with a key

	// SignIn returns token and account from one read, for a connection with a
	// sign-in.
	SignIn func() (accessToken, accountID string, err error)

	Proxy           string // empty = the environment's proxy settings
	MaxPictureBytes int64  // the largest picture that is accepted (FR-22)

	// Recheck checks provider, account and address once more, right before
	// sending (FR-16). Required. Create returns its error unchanged.
	Recheck func() error
}

// String names the provider only, so that no key reaches a log line.
func (c Connection) String() string { return c.Provider }

// GoString is String for %#v.
func (c Connection) GoString() string { return c.Provider }

// NewCaller returns the Caller of a connection. It refuses a provider that
// cannot make pictures (FR-08) and an incomplete Connection.
func NewCaller(c Connection) (Caller, error) {
	return newCaller(c, testseam.ImageAddress(c.Provider, ""), requestTimeLimit)
}

// newCaller is NewCaller with two parts exchangeable for tests. A baseURL
// replaces scheme and host of the row's addresses; "" keeps them.
func newCaller(c Connection, baseURL string, limit time.Duration) (Caller, error) {
	r := rowFor(c.Provider)
	switch {
	case r == nil:
		return nil, fmt.Errorf("provider %q cannot make pictures", c.Provider)
	case c.Recheck == nil:
		return nil, errors.New("image connection has no Recheck")
	case r.signIn && c.SignIn == nil:
		return nil, errors.New("image connection has no SignIn")
	case !r.signIn && c.APIKey == "":
		return nil, errors.New("image connection has no key")
	case c.MaxPictureBytes <= 0:
		return nil, errors.New("image connection has no picture size limit")
	}
	if _, err := newHTTPClient(c.Proxy); err != nil {
		return nil, NewError(CaseNotReached, 0, err.Error())
	}
	createURL, err := atBase(r.createURL, baseURL)
	if err != nil {
		return nil, err
	}
	changeURL, err := atBase(r.changeURL, baseURL)
	if err != nil {
		return nil, err
	}
	return &caller{conn: c, row: r, createURL: createURL, changeURL: changeURL, limit: limit}, nil
}

func atBase(address, baseURL string) (string, error) {
	if baseURL == "" {
		return address, nil
	}
	u, err := url.Parse(address)
	if err != nil {
		return "", fmt.Errorf("image address: %w", err)
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return "", fmt.Errorf("image base address: %w", err)
	}
	u.Scheme, u.Host = base.Scheme, base.Host
	return u.String(), nil
}

// newHTTPClient returns a client for exactly one request: its own transport, so
// that no connection is reused; no redirects; no time limit of its own (FR-14,
// FR-15).
func newHTTPClient(proxy string) (*http.Client, error) {
	client, err := common.NewHTTPClient(proxy)
	if err != nil {
		// The cause quotes the proxy address, which can hold a password.
		return nil, errors.New("the proxy address of the image connection is not valid")
	}
	client.Timeout = 0
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client, nil
}

// caller makes the one request of a connection: JSON out, base64 picture data
// in. Without functions of its own in the row it speaks the Images interface.
type caller struct {
	conn      Connection
	row       *row
	createURL string
	changeURL string
	limit     time.Duration
}

// String and GoString keep the key in conn out of a printed caller.
func (c *caller) String() string   { return c.conn.String() }
func (c *caller) GoString() string { return c.conn.String() }

// Create implements Caller.
func (c *caller) Create(ctx context.Context, r Request) (res Result, err error) {
	token, accountID := c.conn.APIKey, ""
	defer func() { c.logEnd(r, err, token, accountID) }()

	var signInErr error
	if c.row.signIn {
		token, accountID, signInErr = c.conn.SignIn()
		if signInErr == nil && token == "" {
			signInErr = errors.New("the sign-in returned no token")
		}
	}
	if recheckErr := c.conn.Recheck(); recheckErr != nil {
		return Result{}, recheckErr
	}
	if stopAccepted(ctx) {
		// Stop was accepted, for example while the sign-in was refreshed.
		return Result{}, stoppedUnsent(ctx)
	}
	if ctx.Err() != nil { // the refresh above does not listen to Stop
		return Result{}, stopped(ctx)
	}
	if signInErr != nil {
		return Result{}, NewError(CaseSignInEnded, 0, signInErr.Error())
	}

	status, answer, err := c.send(ctx, r, token, accountID)
	if err != nil {
		return Result{}, err
	}
	if status != http.StatusOK {
		e := parseError(answer)
		// The shared content rule knows chat refusals. No refusal of a picture
		// interface has been recorded yet.
		failure := CaseContentRules
		if !common.IsContentPolicyRejection(status, string(answer)) {
			failure = c.row.failure(status, e)
		}
		return Result{}, NewError(failure, status, c.logText(e.logMessage(), r.Prompt, token, accountID))
	}
	return c.parsePicture(answer, pictureCheck(ctx), r.Prompt, token, accountID)
}

// stopped is the error for every end of the caller's ctx, also by a deadline:
// it always matches context.Canceled.
func stopped(ctx context.Context) error {
	return fmt.Errorf("image request stopped (%s): %w", ctx.Err().Error(), context.Canceled)
}

// stoppedUnsent is stopped for a request that an accepted Stop kept from being
// sent. The call ends with the hard cut that follows every accepted Stop, like
// a request that is under way.
func stoppedUnsent(ctx context.Context) error {
	<-ctx.Done()
	return stopped(ctx)
}

// send makes the one request and reads the complete answer. Its error is final.
// Every error is an *Error or stopped; logEnd relies on it.
func (c *caller) send(ctx context.Context, r Request, token, accountID string) (int, []byte, error) {
	unsent := func(step string, err error) error {
		return NewError(CaseNotReached, 0, c.logText(step+": "+err.Error(), r.Prompt, token, accountID))
	}
	body, err := json.Marshal(c.requestBody(r))
	if err != nil {
		return 0, nil, unsent("request body", err)
	}
	address := c.createURL
	if len(r.Images) > 0 {
		address = c.changeURL
	}
	client, err := newHTTPClient(c.conn.Proxy)
	if err != nil {
		return 0, nil, unsent("client", err)
	}
	defer client.CloseIdleConnections()

	limited, cancel := context.WithTimeout(ctx, c.limit)
	defer cancel()
	gate := &sendGate{
		stop: func() bool { return stopAccepted(ctx) }, admit: sendAdmission(ctx), cancel: cancel,
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		return 0, nil, unsent("client", fmt.Errorf("unexpected transport %T", client.Transport))
	}
	gate.guard(transport)
	var connected atomic.Bool
	traced := httptrace.WithClientTrace(limited, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) {
			connected.Store(true)
			gate.decide() // before a byte of the request is written
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				c.logWritten(r)
			}
		},
	})
	req, err := http.NewRequestWithContext(traced, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return 0, nil, unsent("request", err)
	}
	req.GetBody = nil // Go can't send the body a second time (FR-14)
	if c.row.headers != nil {
		c.row.headers(req.Header, token)
	} else {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "omnipus")
	if c.row.signIn {
		setChatGPTHeaders(req.Header, accountID)
	}

	broken := func(err error) error {
		failure := CaseDropped
		switch {
		case ctx.Err() != nil:
			return stopped(ctx)
		case gate.stoppedFirst():
			return stoppedUnsent(ctx)
		case !connected.Load():
			failure = CaseNotReached
		case limited.Err() != nil:
			failure = CaseTimeout
		}
		return NewError(failure, 0, c.logText(err.Error(), r.Prompt, token, accountID))
	}
	if gate.stoppedFirst() { // while the pictures were encoded
		return 0, nil, stoppedUnsent(ctx)
	}
	go gate.watch(limited)
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, broken(err)
	}
	defer resp.Body.Close()

	most := int64(maxErrorAnswerBytes)
	if resp.StatusCode == http.StatusOK {
		most = (c.conn.MaxPictureBytes+2)/3*4 + extraAnswerBytes
	}
	answer, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return 0, nil, broken(err)
	}
	if int64(len(answer)) > most {
		if resp.StatusCode == http.StatusOK {
			return 0, nil, NewError(CaseNoUsablePicture, resp.StatusCode, "").withForm("answer larger than allowed")
		}
		answer = nil // the status alone names the case
	}
	return resp.StatusCode, answer, nil
}

func (c *caller) requestBody(r Request) map[string]any {
	if c.row.body != nil {
		return c.row.body(c.row, r)
	}
	body := map[string]any{
		"model":          r.Model,
		"prompt":         r.Prompt,
		c.row.shapeField: c.row.shapes[r.Shape],
	}
	for field, value := range c.row.fixed {
		body[field] = value
	}
	if c.row.count != nil {
		if field, value := c.row.count(r.Model); field != "" {
			body[field] = value
		}
	}
	if c.row.quality != nil {
		if field, value := c.row.quality(r.Model, r.Quality); field != "" {
			body[field] = value
		}
	}
	if len(r.Images) > 0 {
		images := make([]any, 0, len(r.Images))
		for _, in := range r.Images {
			dataURL := "data:" + in.MIMEType + ";base64," + base64.StdEncoding.EncodeToString(in.Data)
			images = append(images, c.row.image(dataURL))
		}
		body[c.row.imagesField] = images
	}
	return body
}

// pictureAnswer is what is taken out of a complete answer; the rest is dropped
// (FR-17).
type pictureAnswer struct {
	data   string          // the picture in base64; "" = there is none
	usage  json.RawMessage // the object with the token numbers
	reason []byte          // without a picture: the answer's error, for parseError
	form   string          // without a picture: what is missing, for the log
}

// errSecondDocument says that an answer holds something after its JSON document.
var errSecondDocument = errors.New("the answer holds more than one JSON document")

// decodeAnswer reads an answer that is one JSON document. Anything after the
// document other than white space is errSecondDocument.
func decodeAnswer(answer []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(answer))
	if err := dec.Decode(into); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errSecondDocument
	}
	return nil
}

// readImages reads an answer of the Images interface.
func readImages(answer []byte) (pictureAnswer, error) {
	var a struct {
		Data []struct {
			B64JSON string           `json:"b64_json"`
			URL     *json.RawMessage `json:"url"`
			Error   *json.RawMessage `json:"error"`
		} `json:"data"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := decodeAnswer(answer, &a); err != nil {
		return pictureAnswer{}, err
	}
	out := pictureAnswer{usage: a.Usage, reason: answer}
	switch {
	case len(a.Data) == 0:
		out.form = "data missing or empty"
	case a.Data[0].B64JSON != "":
		out.data = a.Data[0].B64JSON
	case a.Data[0].Error != nil:
		out.reason = slices.Concat([]byte(`{"error":`), *a.Data[0].Error, []byte(`}`))
		out.form = "data[0] has an error instead of b64_json"
	case a.Data[0].URL != nil:
		out.form = "data[0] has an address (url) instead of b64_json"
	default:
		out.form = "data[0].b64_json missing or empty"
	}
	return out, nil
}

// parsePicture takes the picture and three numbers out of a complete answer and
// drops the rest (FR-17). Every other form of an answer is an error whose log
// line names the form. Pixel size and full decoding are check, the check of
// the caller (WithPictureCheck, nil for none); it runs here, so that the line
// that ends the call says what the checked picture was.
func (c *caller) parsePicture(
	answer []byte, check func([]byte) error, prompt, token, accountID string,
) (Result, error) {
	unusable := func(form string) (Result, error) {
		return Result{}, NewError(CaseNoUsablePicture, http.StatusOK, "").withForm(form)
	}
	read := readImages
	if c.row.read != nil {
		read = c.row.read
	}
	p, err := read(answer)
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF):
		// The answer was read to its end (send reports a read that broke off as
		// dropped), so a document that stops early is what the provider sent.
		return unusable("JSON cut off")
	case errors.Is(err, errSecondDocument):
		return unusable("more than one JSON document")
	case errors.Is(err, io.EOF):
		return unusable("empty answer")
	case err != nil:
		return unusable("not JSON, or a field has another type")
	}
	if p.data == "" {
		e := parseError(p.reason)
		failure := c.row.failure(http.StatusOK, e)
		switch {
		// Not IsContentPolicyRejection: with status 200 it always says no.
		case common.IsContentPolicyRefusal(string(p.reason)):
			failure = CaseContentRules
		case failure == CaseProviderError: // no reason that the row knows
			failure = CaseNoUsablePicture
		}
		text := c.logText(e.logMessage(), prompt, token, accountID)
		return Result{}, NewError(failure, http.StatusOK, text).withForm(p.form)
	}
	data, err := base64.StdEncoding.DecodeString(p.data)
	switch {
	case err != nil:
		return unusable("picture data is not base64")
	case int64(len(data)) > c.conn.MaxPictureBytes:
		return unusable("picture larger than allowed")
	case !isPicture(data):
		return unusable("picture is not PNG, JPEG or WebP")
	}
	if check != nil {
		if err := check(data); err != nil {
			return unusable("picture refused by the full check: " + c.logText(err.Error(), prompt, token, accountID))
		}
	}
	return Result{Data: data, Usage: c.parseUsage(p.usage)}, nil
}

func isPicture(data []byte) bool {
	switch http.DetectContentType(data) {
	case "image/png", "image/jpeg", "image/webp":
		return true
	default:
		return false
	}
}

func (c *caller) parseUsage(raw json.RawMessage) Usage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return Usage{} // absent or not an object: nothing is reported
	}
	return Usage{
		Input:  tokenNumber(fields[c.row.inputTokens]),
		Output: tokenNumber(fields[c.row.outputTokens]),
		Total:  tokenNumber(fields["total_tokens"]),
	}
}

// tokenNumber returns nil for anything but a whole number from 0 to maxTokens.
func tokenNumber(raw json.RawMessage) *int {
	n, err := strconv.Atoi(string(raw))
	if err != nil || n < 0 || n > maxTokens {
		return nil
	}
	return &n
}

// errorAnswer is what the rows read of an error answer.
type errorAnswer struct {
	kind        string // error.type
	code        string // error.code
	message     string
	limitSource string // error.metadata.limit_source (OpenRouter)
	flagged     bool   // error.metadata names flagged input (OpenRouter)

	notJSON bool // the answer was not a JSON object; message is then the whole answer
	length  int  // bytes of such an answer
}

// logMessage is the message for the log. An answer that is not JSON is not
// quoted, because it can hold anything, also the description in another
// spelling (FR-18): the log gets its length, beside the status it has anyway.
func (e errorAnswer) logMessage() string {
	if e.notJSON {
		return fmt.Sprintf("the answer is not JSON (%d bytes)", e.length)
	}
	return e.message
}

// parseError reads the known fields only. The other fields of an error answer
// can quote the description, which must not reach the log (FR-18).
func parseError(answer []byte) errorAnswer {
	var top map[string]any
	if json.Unmarshal(answer, &top) != nil {
		return errorAnswer{message: string(answer), notJSON: true, length: len(answer)}
	}
	switch inner := top["error"].(type) {
	case map[string]any:
		return errorFields(inner)
	case string:
		return errorAnswer{message: inner}
	}
	return errorFields(top)
}

func errorFields(fields map[string]any) errorAnswer {
	var e errorAnswer
	switch code := fields["code"].(type) {
	case string:
		e.code = code
	case float64:
		e.code = strconv.FormatFloat(code, 'f', -1, 64)
	}
	e.kind, _ = fields["type"].(string)
	e.message, _ = fields["message"].(string)
	if e.message == "" {
		e.message, _ = fields["detail"].(string)
	}
	metadata, _ := fields["metadata"].(map[string]any)
	e.limitSource, _ = metadata["limit_source"].(string)
	_, e.flagged = metadata["flagged_input"]
	return e
}

// textNotCleaned stands in the log for a text that could not be cleaned.
const textNotCleaned = "provider text left out: it could not be cleaned of secrets"

// logText prepares foreign text for NewError: without this call's own secrets,
// also unregistered ones, and without the description (FR-18). A text that
// can't be cleaned is replaced by a fixed sentence.
func (c *caller) logText(text, prompt string, secrets ...string) string {
	for _, s := range secrets {
		if s != "" {
			text = strings.ReplaceAll(text, s, logger.MaskReplacement)
		}
	}
	// Secrets go first: taking out a short description could otherwise split a
	// key so that the cleaning no longer recognizes it.
	masked, ok := logger.MaskSecretText(text)
	if !ok {
		return textNotCleaned
	}
	if prompt != "" {
		masked = strings.ReplaceAll(masked, prompt, descriptionMark)
		masked = withoutQuotedWords(masked, prompt)
	}
	return masked
}

// descriptionMark stands in a log text for the description or a part of it.
const descriptionMark = "[description]"

// quotedWords is the shortest run of words that counts as a quote of the
// description.
const quotedWords = 3

// withoutQuotedWords replaces every run of at least quotedWords words of text
// that stand in the same order, one after the other, in prompt. Words are
// compared without their case and without the signs around them. Shorter
// quotes stay: one or two words of a description are also ordinary words of an
// error text.
func withoutQuotedWords(text, prompt string) string {
	prompted := strings.Fields(prompt)
	for i := range prompted {
		prompted[i] = bareWord(prompted[i])
	}
	runs := make(map[string]bool)
	for i := 0; i+quotedWords <= len(prompted); i++ {
		if run := prompted[i : i+quotedWords]; !slices.Contains(run, "") {
			runs[strings.Join(run, " ")] = true
		}
	}
	if len(runs) == 0 {
		return text
	}

	// The words of text with their places, so that the rest stays as it is.
	type word struct{ start, end int }
	var words []word
	start := -1
	for i, r := range text {
		switch {
		case unicode.IsSpace(r) && start >= 0:
			words = append(words, word{start, i})
			start = -1
		case !unicode.IsSpace(r) && start < 0:
			start = i
		}
	}
	if start >= 0 {
		words = append(words, word{start, len(text)})
	}
	bare := make([]string, len(words))
	for i, w := range words {
		bare[i] = bareWord(text[w.start:w.end])
	}
	quoted := make([]bool, len(words))
	for i := 0; i+quotedWords <= len(words); i++ {
		if runs[strings.Join(bare[i:i+quotedWords], " ")] {
			for j := i; j < i+quotedWords; j++ {
				quoted[j] = true
			}
		}
	}

	var out strings.Builder
	kept := 0
	for i := 0; i < len(words); i++ {
		if !quoted[i] {
			continue
		}
		last := i
		for last+1 < len(words) && quoted[last+1] {
			last++
		}
		out.WriteString(text[kept:words[i].start])
		out.WriteString(descriptionMark)
		kept = words[last].end
		i = last
	}
	out.WriteString(text[kept:])
	return out.String()
}

// bareWord is a word in lower case without the signs before and after it.
func bareWord(word string) string {
	return strings.ToLower(strings.TrimFunc(word, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}))
}

// logWritten is the line that a request has left completely (FR-18).
func (c *caller) logWritten(r Request) {
	sums := make([]string, 0, len(r.Images))
	for _, in := range r.Images {
		sum := sha256.Sum256(in.Data)
		sums = append(sums, hex.EncodeToString(sum[:]))
	}
	logger.InfoCF(logComponent, "picture request written out", map[string]any{
		"call_id":       r.CallID,
		"connection":    c.conn.Provider,
		"model":         r.Model,
		"images_sha256": sums,
	})
}

// logEnd is the one line at the end of every call (FR-18).
func (c *caller) logEnd(r Request, err error, token, accountID string) {
	fields := map[string]any{"call_id": r.CallID, "connection": c.conn.Provider, "model": r.Model}
	var failure *Error
	switch {
	case err == nil:
		fields["outcome"] = "picture received"
		fields["status"] = http.StatusOK
		logger.InfoCF(logComponent, "picture call ended", fields)
		return
	case errors.As(err, &failure):
		fields["outcome"] = string(failure.Case)
		fields["kind"] = string(failure.Kind())
		fields["status"] = failure.Status
		fields["provider_text"] = failure.ProviderTextForLog()
		if failure.form != "" {
			fields["answer_form"] = failure.form
		}
	case errors.Is(err, context.Canceled):
		fields["outcome"] = "stopped"
	default: // only an error of Recheck
		cause := c.logText(err.Error(), r.Prompt, token, accountID)
		fields["outcome"] = "failed before sending"
		fields["cause"] = NewError(CaseProviderError, 0, cause).ProviderTextForLog()
	}
	logger.WarnCF(logComponent, "picture call ended", fields)
}
