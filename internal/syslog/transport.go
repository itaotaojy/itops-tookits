package syslog

import (
	"crypto/tls"
	"fmt"
	"net"
	"sync"
	"time"
)

// Transport 是传输 SPI：新传输方式（Unix socket、自定义帧协议等）实现本接口并
// RegisterTransport 注册后，发送器可按 ServerConfig.Transport 选择。
type Transport interface {
	Kind() string
	Connect(host string, port int) error
	// Send 发送一条报文；UDP 为无连接逐包，TCP/TLS 为长连接追加换行帧。
	Send(data []byte) error
	Close() error
}

// TransportCtor 创建一个传输实例。
type TransportCtor func() Transport

var (
	transportMu sync.RWMutex
	transports  = map[string]TransportCtor{}
)

// RegisterTransport 注册传输方式构造器。
func RegisterTransport(kind string, ctor TransportCtor) {
	if ctor == nil {
		return
	}
	transportMu.Lock()
	defer transportMu.Unlock()
	transports[kind] = ctor
}

// NewTransport 按 kind 创建并连接传输实例。
func NewTransport(kind string, host string, port int) (Transport, error) {
	transportMu.RLock()
	ctor, ok := transports[kind]
	transportMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("未注册的传输方式: %q", kind)
	}
	tr := ctor()
	if err := tr.Connect(host, port); err != nil {
		_ = tr.Close()
		return nil, err
	}
	return tr, nil
}

// ---------- UDP ----------

type udpTransport struct {
	conn *net.UDPConn
	addr *net.UDPAddr
}

func (u *udpTransport) Kind() string { return "udp" }

func (u *udpTransport) Connect(host string, port int) error {
	addr, err := net.ResolveUDPAddr("udp", fmt.Sprintf("%s:%d", host, port))
	if err != nil {
		return err
	}
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		return err
	}
	u.conn, u.addr = conn, addr
	return nil
}

func (u *udpTransport) Send(data []byte) error {
	// DialUDP 建立的是已连接套接字，必须用 Write 发送到对端；
	// WriteToUDP 只允许在未连接（ListenUDP）套接字上使用，混用会报
	// "use of WriteTo with pre-connected connection"。
	_, err := u.conn.Write(data)
	return err
}

func (u *udpTransport) Close() error {
	if u.conn != nil {
		return u.conn.Close()
	}
	return nil
}

// ---------- TCP ----------

type tcpTransport struct {
	conn net.Conn
}

func (t *tcpTransport) Kind() string { return "tcp" }

func (t *tcpTransport) Connect(host string, port int) error {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, port), 5*time.Second)
	t.conn = conn
	return err
}

func (t *tcpTransport) Send(data []byte) error {
	frame := append(append([]byte{}, data...), '\n')
	_, err := t.conn.Write(frame)
	return err
}

func (t *tcpTransport) Close() error {
	if t.conn != nil {
		return t.conn.Close()
	}
	return nil
}

// ---------- TLS ----------

type tlsTransport struct {
	conn net.Conn
}

func (t *tlsTransport) Kind() string { return "tls" }

func (t *tlsTransport) Connect(host string, port int) error {
	conf := &tls.Config{InsecureSkipVerify: true} // 自检/Mock 场景：不校验服务端证书
	conn, err := tls.Dial("tcp", fmt.Sprintf("%s:%d", host, port), conf)
	t.conn = conn
	return err
}

func (t *tlsTransport) Send(data []byte) error {
	frame := append(append([]byte{}, data...), '\n')
	_, err := t.conn.Write(frame)
	return err
}

func (t *tlsTransport) Close() error {
	if t.conn != nil {
		return t.conn.Close()
	}
	return nil
}

func init() {
	RegisterTransport("udp", func() Transport { return &udpTransport{} })
	RegisterTransport("tcp", func() Transport { return &tcpTransport{} })
	RegisterTransport("tls", func() Transport { return &tlsTransport{} })
}
