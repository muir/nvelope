package nvelope_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"

	"github.com/muir/nvelope"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	_ http.Flusher  = (*nvelope.DeferredWriter)(nil)
	_ http.Hijacker = (*nvelope.DeferredWriter)(nil)
	_ http.Pusher   = (*nvelope.DeferredWriter)(nil)
)

type testResponseWriter struct {
	header             http.Header
	simulateWriteError error
	buffer             []byte
	code               int
}

var _ http.ResponseWriter = &testResponseWriter{}

func (w *testResponseWriter) Header() http.Header { return w.header }
func (w *testResponseWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}

func (w *testResponseWriter) Write(b []byte) (int, error) {
	if w.simulateWriteError != nil {
		// nolint:errorlint
		if w.simulateWriteError == io.ErrShortWrite {
			if len(b) == 0 {
				return 0, nil
			}
			w.buffer = append(w.buffer, b[0])
			w.simulateWriteError = nil
			return 1, io.ErrShortWrite
		}
		return 0, w.simulateWriteError
	}
	w.buffer = append(w.buffer, b...)
	if w.code == 0 {
		w.code = 200
	}
	return len(b), nil
}

func TestUnderlyingWriter(t *testing.T) {
	tw := &testResponseWriter{header: make(http.Header)}
	tw.header.Set("X", "Y")
	w, _ := nvelope.NewDeferredWriter(tw)
	tw.header.Set("Foo", "bar")
	tw.header.Set("A", "B")
	w.Header().Set("Baz", "bap")
	w.Header().Set("A", "C")
	_, _ = w.Write([]byte("howdy"))
	_, _, err := w.Body()
	assert.NoError(t, err, "body before Underlying")
	assert.Equal(t, tw, w.UnderlyingWriter())
	_, _, err = w.Body()
	assert.Error(t, err, "body after Underlying")
	assert.Equal(t, tw, w.UnderlyingWriter())
	assert.Equal(t, []byte(nil), tw.buffer, "underlying buffer after two calls")
	assert.Empty(t, tw.header["Foo"], "Foo")
	assert.Equal(t, tw.header.Get("Baz"), "bap", "Baz")
	assert.Equal(t, tw.header.Get("A"), "C", "A")
	assert.Equal(t, tw.header.Get("X"), "Y", "X")
}

func TestFlush(t *testing.T) {
	tw := &testResponseWriter{header: make(http.Header)}
	tw.Header().Set("a", "b")
	w, _ := nvelope.NewDeferredWriter(tw)
	_, _ = w.Write([]byte("howdy"))
	assert.Empty(t, tw.buffer, "no write before flush")
	assert.Equal(t, "b", w.Header().Get("a"), "original header still there")
	w.Header().Set("c", "d")
	assert.Equal(t, "", tw.Header().Get("c"), "original header untouched with new key")
	w.Header().Set("a", "d")
	assert.Equal(t, "", tw.Header().Get("c"), "original header untouched with existing key")
	assert.Equal(t, "d", w.Header().Get("c"), "new header override works though")
	w.WriteHeader(http.StatusSeeOther)
	body, code, err := w.Body()
	assert.NoError(t, err, "body")
	assert.Equal(t, http.StatusSeeOther, code, "body code")
	assert.Equal(t, []byte("howdy"), body, code, "body")
	assert.Equal(t, 0, tw.code, "code not written before flush")
	assert.False(t, w.Done(), "done before flush")
	require.NoError(t, w.FlushError(), "flush")
	assert.True(t, w.Done(), "done after flush")
	assert.Equal(t, "howdy", string(tw.buffer), "write after flush")
	assert.Equal(t, http.StatusSeeOther, tw.code, "code written after flush")
	assert.Equal(t, "d", tw.Header().Get("c"), "new header written - c")
	assert.Equal(t, "d", tw.Header().Get("a"), "new header written - a")
	body, code, err = w.Body()
	assert.NoError(t, err, "body")
	assert.Equal(t, http.StatusSeeOther, code, "body code")
	assert.Equal(t, []byte("howdy"), body, code, "body")
}

func TestReset(t *testing.T) {
	tw := &testResponseWriter{header: make(http.Header)}
	tw.Header().Set("a", "b")
	w, _ := nvelope.NewDeferredWriter(tw)

	_, _ = w.Write([]byte("doody"))
	w.Header().Set("c", "e")
	w.Header().Set("a", "e")
	w.Header().Set("d", "g")
	w.WriteHeader(109)

	require.NoError(t, w.Reset())

	_, _ = w.Write([]byte("howdy"))
	w.Header().Set("c", "d")
	w.Header().Set("a", "d")
	w.WriteHeader(http.StatusSeeOther)

	require.NoError(t, w.FlushError(), "flush")

	assert.Equal(t, "howdy", string(tw.buffer), "write after flush")
	assert.Equal(t, http.StatusSeeOther, tw.code, "code written after flush")
	assert.Equal(t, "d", tw.Header().Get("c"), "new header written - c")
	assert.Equal(t, "d", tw.Header().Get("a"), "new header written - a")
	assert.Equal(t, "", tw.Header().Get("d"), "new header not written - d")
}

func TestFlushErrShortWrite(t *testing.T) {
	tw := &testResponseWriter{header: make(http.Header)}
	w, _ := nvelope.NewDeferredWriter(tw)

	tw.simulateWriteError = io.ErrShortWrite
	_, _ = w.Write([]byte("howdy"))

	require.NoError(t, w.FlushError(), "flush")
	assert.Equal(t, "howdy", string(tw.buffer), "write after flush")
}

func TestFlushError(t *testing.T) {
	tw := &testResponseWriter{header: make(http.Header)}
	w, _ := nvelope.NewDeferredWriter(tw)

	tw.simulateWriteError = fmt.Errorf("an error")
	_, _ = w.Write([]byte("howdy"))

	assert.Error(t, w.FlushError(), "flush error")
}

func TestPreserveHeader(t *testing.T) {
	tw := &testResponseWriter{header: make(http.Header)}
	tw.Header().Set("a", "b")
	tw.Header().Set("b", "c")
	w, _ := nvelope.NewDeferredWriter(tw)

	w.Header().Set("a", "B")
	w.Header().Set("c", "d")

	w.PreserveHeader()

	require.NoError(t, w.Reset())
	w.Header().Set("a", "x")
	w.Header().Set("d", "x")

	require.NoError(t, w.Reset())
	require.NoError(t, w.FlushError())

	assert.Equal(t, "B", tw.Header().Get("a"), "new header written - a")
	assert.Equal(t, "c", tw.Header().Get("b"), "new header written - b")
	assert.Equal(t, "d", tw.Header().Get("c"), "new header written - c")
	assert.Equal(t, "", tw.Header().Get("d"), "new header written - d")
}

func TestHTTPError(t *testing.T) {
	tw := &testResponseWriter{header: make(http.Header)}
	w, _ := nvelope.NewDeferredWriter(tw)
	http.Error(w, "foo", http.StatusForbidden)
	assert.NoError(t, w.FlushError())
	assert.Equal(t, http.StatusForbidden, tw.code)
}

// optionalResponseWriter records flush, hijack, and push on top of the
// buffered test writer. Methods are present so DeferredWriter can delegate.
type optionalResponseWriter struct {
	testResponseWriter
	flushes    int
	hijacked   bool
	hijackErr  error
	conn       net.Conn
	bufrw      *bufio.ReadWriter
	pushTarget string
	pushOpts   *http.PushOptions
	pushErr    error
}

func (w *optionalResponseWriter) Flush() { w.flushes++ }

func (w *optionalResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if w.hijackErr != nil {
		return nil, nil, w.hijackErr
	}
	w.hijacked = true
	return w.conn, w.bufrw, nil
}

func (w *optionalResponseWriter) Push(target string, opts *http.PushOptions) error {
	w.pushTarget = target
	w.pushOpts = opts
	return w.pushErr
}

func TestFlusherCommitsDeferredBytes(t *testing.T) {
	tw := &optionalResponseWriter{testResponseWriter: testResponseWriter{header: make(http.Header)}}
	tw.Header().Set("a", "b")
	dw, rw := nvelope.NewDeferredWriter(tw)

	flusher, ok := rw.(http.Flusher)
	require.True(t, ok, "injected writer implements http.Flusher")
	var asResponseWriter http.ResponseWriter = dw
	_, ok = asResponseWriter.(http.Flusher)
	require.True(t, ok, "DeferredWriter itself implements http.Flusher")

	_, _ = dw.Write([]byte("howdy"))
	dw.Header().Set("c", "d")
	dw.WriteHeader(http.StatusSeeOther)
	assert.Empty(t, tw.buffer, "no write before flush")
	assert.Equal(t, 0, tw.flushes, "base not flushed yet")

	flusher.Flush()

	assert.Equal(t, "howdy", string(tw.buffer), "deferred bytes committed")
	assert.Equal(t, http.StatusSeeOther, tw.code, "status committed")
	assert.Equal(t, "d", tw.Header().Get("c"), "header committed")
	assert.Equal(t, 1, tw.flushes, "base flushed after commit")
	assert.True(t, dw.Done(), "passthrough after flush")

	flusher.Flush()
	assert.Equal(t, "howdy", string(tw.buffer), "second flush does not rewrite the body")
	assert.Equal(t, 2, tw.flushes, "later flushes reach the base writer")

	assert.Error(t, dw.FlushError(), "error flush still fails once committed")
}

func TestFlusherSkipsBaseFlushWhenCommitFails(t *testing.T) {
	tw := &optionalResponseWriter{
		testResponseWriter: testResponseWriter{
			header:             make(http.Header),
			simulateWriteError: fmt.Errorf("an error"),
		},
	}
	dw, rw := nvelope.NewDeferredWriter(tw)
	_, _ = dw.Write([]byte("howdy"))
	rw.(http.Flusher).Flush()
	assert.Empty(t, tw.buffer, "failed commit is not presented as a success")
	assert.Equal(t, 0, tw.flushes, "base is not flushed after a failed commit")
	assert.Error(t, dw.FlushError(), "writer is already past the deferred commit")
}

func TestHijackDoesNotFlush(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
	})
	bufrw := bufio.NewReadWriter(bufio.NewReader(server), bufio.NewWriter(server))
	tw := &optionalResponseWriter{
		testResponseWriter: testResponseWriter{header: make(http.Header)},
		conn:               server,
		bufrw:              bufrw,
	}
	dw, rw := nvelope.NewDeferredWriter(tw)
	_, _ = dw.Write([]byte("held"))
	dw.WriteHeader(http.StatusOK)
	dw.Header().Set("X-Hold", "1")

	hijacker, ok := rw.(http.Hijacker)
	require.True(t, ok, "injected writer implements http.Hijacker")
	conn, brw, err := hijacker.Hijack()
	require.NoError(t, err)
	assert.Equal(t, server, conn)
	assert.Equal(t, bufrw, brw)
	assert.Empty(t, tw.buffer, "hijack does not commit deferred bytes")
	assert.Equal(t, 0, tw.code, "hijack does not write the status")
	assert.Equal(t, "", tw.Header().Get("X-Hold"), "hijack does not copy deferred headers")
	assert.Equal(t, 0, tw.flushes, "hijack does not flush the base writer")
	assert.True(t, tw.hijacked)

	assert.Error(t, dw.FlushError(), "flush after hijack")
	assert.Error(t, dw.Reset(), "reset after hijack")
	rw.(http.Flusher).Flush()
	assert.Empty(t, tw.buffer, "interface flush after hijack does not commit")
	assert.Equal(t, 0, tw.flushes, "interface flush after hijack does not flush the base")

	_, _, err = dw.Hijack()
	assert.Error(t, err, "second hijack")
}

func TestHijackUnsupported(t *testing.T) {
	tw := &testResponseWriter{header: make(http.Header)}
	dw, rw := nvelope.NewDeferredWriter(tw)
	_, ok := rw.(http.Hijacker)
	require.True(t, ok, "DeferredWriter implements Hijacker even when the base does not")

	_, _, err := dw.Hijack()
	assert.Error(t, err)

	_, _ = dw.Write([]byte("howdy"))
	require.NoError(t, dw.FlushError(), "failed hijack leaves the deferred writer usable")
	assert.Equal(t, "howdy", string(tw.buffer))
}

func TestHijackBaseError(t *testing.T) {
	tw := &optionalResponseWriter{
		testResponseWriter: testResponseWriter{header: make(http.Header)},
		hijackErr:          fmt.Errorf("no hijack"),
	}
	dw, _ := nvelope.NewDeferredWriter(tw)
	_, _ = dw.Write([]byte("howdy"))
	_, _, err := dw.Hijack()
	assert.Error(t, err)
	assert.False(t, tw.hijacked)
	require.NoError(t, dw.Reset())
	require.NoError(t, dw.FlushError())
}

func TestPushDelegates(t *testing.T) {
	opts := &http.PushOptions{Method: http.MethodGet, Header: http.Header{"Accept": []string{"text/plain"}}}
	tw := &optionalResponseWriter{testResponseWriter: testResponseWriter{header: make(http.Header)}}
	dw, rw := nvelope.NewDeferredWriter(tw)
	_, _ = dw.Write([]byte("held"))

	pusher, ok := rw.(http.Pusher)
	require.True(t, ok, "injected writer implements http.Pusher")
	require.NoError(t, pusher.Push("/asset", opts))
	assert.Equal(t, "/asset", tw.pushTarget)
	assert.Equal(t, opts, tw.pushOpts)
	assert.Empty(t, tw.buffer, "push does not commit deferred bytes")
	assert.Equal(t, 0, tw.flushes, "push does not flush")

	body, _, err := dw.Body()
	require.NoError(t, err)
	assert.Equal(t, []byte("held"), body, "deferred body still buffered")
}

func TestPushUnsupported(t *testing.T) {
	tw := &testResponseWriter{header: make(http.Header)}
	dw, rw := nvelope.NewDeferredWriter(tw)
	_, ok := rw.(http.Pusher)
	require.True(t, ok)

	err := dw.Push("/asset", nil)
	assert.ErrorIs(t, err, http.ErrNotSupported)
	_, _ = dw.Write([]byte("howdy"))
	require.NoError(t, dw.FlushError())
	assert.Equal(t, "howdy", string(tw.buffer))
}

func TestResponseControllerReportsCommitError(t *testing.T) {
	tw := &testResponseWriter{
		header:             make(http.Header),
		simulateWriteError: fmt.Errorf("an error"),
	}
	dw, _ := nvelope.NewDeferredWriter(tw)
	_, _ = dw.Write([]byte("howdy"))
	err := http.NewResponseController(dw).Flush()
	assert.Error(t, err, "ResponseController uses FlushError")
}

func TestPushBaseError(t *testing.T) {
	tw := &optionalResponseWriter{
		testResponseWriter: testResponseWriter{header: make(http.Header)},
		pushErr:            fmt.Errorf("push failed"),
	}
	dw, _ := nvelope.NewDeferredWriter(tw)
	err := dw.Push("/asset", nil)
	assert.EqualError(t, err, "push failed")
}
