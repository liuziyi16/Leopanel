package outbound

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"
)

// echoServer accepts one connection and echoes a line back.
func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		io.Copy(conn, conn)
	}()
	return ln.Addr().String()
}

func TestDialViaHTTPProxy(t *testing.T) {
	target := echoServer(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		line, _ := br.ReadString('\n')
		if !strings.HasPrefix(line, "CONNECT "+target+" ") {
			t.Errorf("bad CONNECT line %q", line)
		}
		for {
			l, err := br.ReadString('\n')
			if err != nil || l == "\r\n" {
				break
			}
			if strings.HasPrefix(l, "Proxy-Authorization: Basic ") {
				// user:pass present
			}
		}
		up, err := net.Dial("tcp", target)
		if err != nil {
			return
		}
		defer up.Close()
		conn.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
		go io.Copy(up, br)
		io.Copy(conn, up)
	}()
	proxy, _ := url.Parse("http://user:pass@" + ln.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := DialViaProxy(ctx, proxy, target)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte("ping\n"))
	buf := make([]byte, 5)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ping\n" {
		t.Fatalf("echo = %q, %v", buf, err)
	}
}

func TestDialViaSocks5(t *testing.T) {
	target := echoServer(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 512)
		// greeting
		if _, err := io.ReadFull(conn, buf[:2]); err != nil {
			return
		}
		n := int(buf[1])
		io.ReadFull(conn, buf[:n])
		conn.Write([]byte{0x05, 0x00})
		// request: ver cmd rsv atyp addr port (atyp 1=IPv4, 3=domain)
		io.ReadFull(conn, buf[:4])
		var host string
		var port int
		if buf[3] == 0x01 {
			io.ReadFull(conn, buf[:6])
			host = net.IP(buf[:4]).String()
			port = int(buf[4])<<8 | int(buf[5])
		} else {
			io.ReadFull(conn, buf[:1])
			hostLen := int(buf[0])
			io.ReadFull(conn, buf[:hostLen+2])
			host = string(buf[:hostLen])
			port = int(buf[hostLen])<<8 | int(buf[hostLen+1])
		}
		up, err := net.Dial("tcp", net.JoinHostPort(host, itoa(port)))
		if err != nil {
			conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
			return
		}
		defer up.Close()
		conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
		go io.Copy(up, conn)
		io.Copy(conn, up)
	}()
	proxy, _ := url.Parse("socks5://" + ln.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := DialViaProxy(ctx, proxy, target)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte("pong\n"))
	buf := make([]byte, 5)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "pong\n" {
		t.Fatalf("echo = %q, %v", buf, err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestDefaults(t *testing.T) {
	r := DefaultRoutes()
	if !r[TMDBAPI] || !r[TMDBImage] || !r[MediaBangumi] {
		t.Fatal("TMDB/Bangumi must default to proxied (legacy behaviour)")
	}
	for _, c := range Categories {
		if c != TMDBAPI && c != TMDBImage && c != MediaBangumi && r[c] {
			t.Fatalf("%s must default to direct", c)
		}
		if !Known(c) {
			t.Fatalf("%s not known", c)
		}
	}
}
