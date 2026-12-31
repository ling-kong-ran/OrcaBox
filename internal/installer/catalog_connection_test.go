package installer

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestCatalogConnectionErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		hint string
	}{
		{context.Canceled, "取消"},
		{context.DeadlineExceeded, "超时"},
		{&net.DNSError{Name: "private-name", Err: "private-error"}, "DNS"},
		{x509.UnknownAuthorityError{}, "不信任"},
		{x509.HostnameError{Host: "private-host"}, "不匹配"},
		{x509.CertificateInvalidError{Reason: x509.Expired}, "有效期"},
		{errors.New("private-message"), "端口"},
	} {
		got := catalogConnectionError(&url.Error{Op: "Get", URL: "https://private-url", Err: tc.err}).Error()
		if !strings.Contains(got, tc.hint) || strings.Contains(got, "private") {
			t.Fatal("incorrect network diagnosis", tc.hint)
		}
	}
}

func TestCatalogUntrustedTLSDoesNotSendCredential(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request reached an untrusted endpoint")
	}))
	defer server.Close()
	_, err := queryCatalog(context.Background(), server.URL+"/v1/models", "synthetic-secret")
	if err == nil || !strings.Contains(err.Error(), "证书") || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatal("missing sanitized certificate error")
	}
}
