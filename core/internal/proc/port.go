package proc

import (
	"errors"
	"net"
	"os"
	"syscall"
)

// PortFree reports whether nothing is accepting TCP connections on port.
func PortFree(port int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	ln4, err := net.Listen("tcp4", ":"+itoa(port))
	if err != nil {
		return false
	}
	_ = ln4.Close()
	ln6, err := net.Listen("tcp6", ":"+itoa(port))
	if err != nil {
		return addrUnsupported(err)
	}
	_ = ln6.Close()
	return true
}

func addrUnsupported(err error) bool {
	var op *net.OpError
	if !errors.As(err, &op) {
		return false
	}
	var se *os.SyscallError
	if !errors.As(op.Err, &se) {
		return false
	}
	errno, ok := se.Err.(syscall.Errno)
	if !ok {
		return false
	}
	return errno == syscall.EAFNOSUPPORT || errno == syscall.EPROTONOSUPPORT
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
