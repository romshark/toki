// Package pipeconn carries gRPC over the standard input and output of a process,
// which connect Toki and a plugin.
package pipeconn

import (
	"io"
	"net"
	"sync"
	"time"
)

// Conn is a [net.Conn] that reads from a reader and writes to a writer.
// Its deadlines have no effect.
type Conn struct {
	r       io.Reader
	w       io.Writer
	onClose func() error
	once    sync.Once
	err     error
	closed  chan struct{}
}

// New returns a connection that reads r and writes w.
// Closing it calls onClose.
func New(r io.Reader, w io.Writer, onClose func() error) *Conn {
	return &Conn{r: r, w: w, onClose: onClose, closed: make(chan struct{})}
}

func (c *Conn) Read(b []byte) (int, error)  { return c.r.Read(b) }
func (c *Conn) Write(b []byte) (int, error) { return c.w.Write(b) }

// Close calls the function onClose of c once and returns its error.
func (c *Conn) Close() error {
	c.once.Do(func() {
		c.err = c.onClose()
		close(c.closed)
	})
	return c.err
}

func (*Conn) LocalAddr() net.Addr              { return addr{} }
func (*Conn) RemoteAddr() net.Addr             { return addr{} }
func (*Conn) SetDeadline(time.Time) error      { return nil }
func (*Conn) SetReadDeadline(time.Time) error  { return nil }
func (*Conn) SetWriteDeadline(time.Time) error { return nil }

// Listener returns a listener that accepts c once. Then its Accept waits
// until c is closed and returns [net.ErrClosed].
func (c *Conn) Listener() net.Listener { return &listener{c: c} }

type addr struct{}

func (addr) Network() string { return "pipe" }
func (addr) String() string  { return "pipe" }

type listener struct {
	c        *Conn
	accepted sync.Once
}

func (l *listener) Accept() (net.Conn, error) {
	var conn net.Conn
	l.accepted.Do(func() { conn = l.c })
	if conn != nil {
		return conn, nil
	}
	<-l.c.closed
	return nil, net.ErrClosed
}

func (l *listener) Close() error   { return l.c.Close() }
func (l *listener) Addr() net.Addr { return addr{} }
