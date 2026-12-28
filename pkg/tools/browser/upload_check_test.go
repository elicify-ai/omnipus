package browser

// upload_check_test.go: what the upload tool says after it asked the page which
// files its field holds.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// uploadPage serves a page with a field for several files. onChange runs when
// files were put into the field f; the page prints their names before that.
func uploadPage(t *testing.T, onChange string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<!doctype html><input type="file" id="f" multiple><pre id="picked"></pre><script>
const f = document.getElementById('f');
f.onchange = () => {
  document.getElementById('picked').textContent = [...f.files].map(x => x.name + ' ' + x.size).join('\n');
  %s
};</script>`, onChange)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// A page that keeps only the first of two files: the tool names the other one.
func TestUpload_NamesTheFileThatThePageDoesNotHold(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	parityNavigate(t, registry, uploadPage(t,
		`const one = new DataTransfer(); one.items.add(f.files[0]); f.files = one.files;`))
	paths, _ := writeNamedFiles(t, home, []string{"first.txt", "second.txt"})

	res := parityExec(t, registry, "browser_upload_file", map[string]any{"path": paths, "selector": "#f"})
	require.True(t, res.IsError, "one file is missing, so this is no success; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, `second.txt" is not in the file field of the page`, "the missing file is named")
	require.Regexp(t, `The field holds "[^"]*first\.txt"\.`, res.ForLLM, "and the one that is there")
	require.Contains(t, res.ForLLM, "The site may already have received", "nothing claims that nothing arrived")
}

// Many pages take the files at once and empty the field. That is no error, but
// the result says that nobody can check it.
func TestUpload_AFieldThatIsEmptyAgainIsNoError(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	parityNavigate(t, registry, uploadPage(t, `f.value = '';`))
	paths, want := writeNamedFiles(t, home, []string{"first.txt", "second.txt"})

	res := parityExec(t, registry, "browser_upload_file", map[string]any{"path": paths, "selector": "#f"})
	require.False(t, res.IsError, "the page took the files; got: %s", res.ForLLM)
	require.Equal(t, want, pickedFiles(t, registry), "the page got both files")
	require.Contains(t, res.ForLLM, "Handed to the page; the site may already have received it.")
	require.Contains(t, res.ForLLM, "The page has already taken the files over and emptied the field, "+
		"so whether all of them arrived can't be checked.")
}

// Nobody can ask a drop area what it took, and the result says so.
func TestUpload_ADropSaysThatItCannotBeChecked(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/upload"))
	paths, _ := writeNamedFiles(t, home, []string{"first.txt"})

	res := parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": paths, "text": "Drop here", "drop": true})
	require.False(t, res.IsError, "the drop must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Whether the page took all of the dropped files can't be checked.")
	require.Eventually(t, func() bool { return len(srv.Of("file-dropped")) > 0 },
		5*time.Second, 25*time.Millisecond, "the page saw the drop")
}
