package billing_test

import (
	"net"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/stretchr/testify/require"

	"github.com/free5gc/webconsole/backend/billing"
	"github.com/free5gc/webconsole/backend/factory"
)

// setCredentials points the client at the server's own port, so that FTPLogin
// logs in to the billing server under test.
func setCredentials(basePath string, port int, user, password string) {
	factory.WebuiConfig = &factory.Config{Configuration: &factory.Configuration{
		BillingServer: &factory.BillingServer{
			HostIPv4:    "127.0.0.1",
			ListenPort:  port,
			Port:        port,
			BastPath:    basePath,
			FtpUser:     user,
			FtpPassword: password,
		},
	}}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { require.NoError(t, l.Close()) }()
	return l.Addr().(*net.TCPAddr).Port
}

func login() error {
	c, err := billing.FTPLogin()
	if err != nil {
		return err
	}
	return c.Quit()
}

func TestBillingServerAndClientUseTheFtpCredentials(t *testing.T) {
	tests := []struct {
		name           string
		user, password string
		// a login that the server must refuse
		otherUser, otherPassword string
	}{
		{name: "default", otherUser: "billing", otherPassword: "s3cret"},
		{name: "configured", user: "billing", password: "s3cret"}, // the default pair is refused
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prev := factory.WebuiConfig
			t.Cleanup(func() { factory.WebuiConfig = prev })

			basePath, port := filepath.Join(t.TempDir(), "cdr"), freePort(t)
			setCredentials(basePath, port, tt.user, tt.password)

			var wg sync.WaitGroup
			wg.Add(1)
			server := billing.OpenServer(&wg)
			require.NotNil(t, server)
			t.Cleanup(server.Stop)

			// Wait for the listener before logging in: a login still in flight
			// when the server stops makes ftpserver panic.
			require.Eventually(t, func() bool {
				c, err := ftp.Dial("127.0.0.1:" + strconv.Itoa(port))
				return err == nil && c.Quit() == nil
			}, 5*time.Second, 20*time.Millisecond)
			require.NoError(t, login(), "the client must log in with the server's credentials")

			setCredentials(basePath, port, tt.otherUser, tt.otherPassword)
			require.ErrorContains(t, login(), "530")
		})
	}
}
