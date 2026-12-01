package WebUI

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"golang.org/x/crypto/bcrypt"

	"github.com/free5gc/webconsole/backend/internal/db"
	"github.com/free5gc/webconsole/backend/internal/db/mocks"
	"github.com/free5gc/webconsole/backend/webui_context"
)

func TestChangePasswordInfo(t *testing.T) {
	const (
		tenantID = "tenant-a"
		userID   = "user-a"
		email    = "a@example.com"
		password = "new-password"
	)

	self := webui_context.GetSelf()
	oldKey, oldDB := jwtKey, self.DB
	jwtKey = "change-password-test-key"
	t.Cleanup(func() {
		jwtKey, self.DB = oldKey, oldDB
	})

	router := gin.New()
	AddService(router)
	tests := []struct {
		name       string
		subject    interface{}
		body       string
		missing    bool
		unsigned   bool
		wantStatus int
	}{
		{
			name: "own email", subject: userID,
			body:       `{"email":"a@example.com","encryptedPassword":"new-password"}`,
			wantStatus: http.StatusOK,
		},
		{
			name: "other user identity in body", subject: userID,
			body: `{"email":"b@example.com","userId":"user-b","tenantId":"tenant-b",` +
				`"encryptedPassword":"new-password"}`,
			wantStatus: http.StatusOK,
		},
		{
			name: "email omitted", subject: userID,
			body: `{"encryptedPassword":"new-password"}`, wantStatus: http.StatusOK,
		},
		{name: "missing subject", wantStatus: http.StatusUnauthorized},
		{name: "empty subject", subject: "", wantStatus: http.StatusUnauthorized},
		{name: "non-string subject", subject: 123, wantStatus: http.StatusUnauthorized},
		{name: "no token", unsigned: true, wantStatus: http.StatusUnauthorized},
		{name: "deleted user", subject: userID, missing: true, wantStatus: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Unexpected calls fail the test: unauthorized requests must not
			// access the database, and a missing user must not cause a write.
			store := mocks.NewMockWebconsoleDbOperation(gomock.NewController(t))
			self.DB = store

			var written db.Document
			switch {
			case tt.missing:
				store.EXPECT().GetUser(gomock.Any(), tenantID, userID).Return(nil, db.ErrNotFound)
			case tt.wantStatus == http.StatusOK:
				store.EXPECT().GetUser(gomock.Any(), tenantID, userID).Return(db.Document{
					"tenantId": tenantID, "userId": userID,
					"email": email, "encryptedPassword": "old-hash",
				}, nil)
				// Only the token owner's record may be updated, whatever the body says.
				store.EXPECT().PutUser(gomock.Any(), tenantID, userID, gomock.Any()).
					DoAndReturn(func(_ context.Context, _, _ string, user db.Document) error {
						written = user
						return nil
					})
			}

			body := tt.body
			if body == "" {
				body = `{"encryptedPassword":"new-password"}`
			}
			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
				"/api/change-password", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			if !tt.unsigned {
				claims := jwt.MapClaims{"tenantId": tenantID, "email": email, "exp": time.Now().Add(time.Hour).Unix()}
				if tt.subject != nil {
					claims["sub"] = tt.subject
				}
				token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(jwtKey))
				require.NoError(t, err)
				req.Header.Set("Token", token)
			}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			require.Equal(t, tt.wantStatus, recorder.Code, recorder.Body.String())
			if tt.wantStatus != http.StatusOK {
				return
			}

			require.Equal(t, userID, written["userId"])
			require.Equal(t, tenantID, written["tenantId"])
			require.Equal(t, email, written["email"])
			hash, ok := written["encryptedPassword"].(string)
			require.True(t, ok)
			require.NoError(t, bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)))
			var returned User
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &returned))
			require.Equal(t, userID, returned.UserId)
		})
	}
}
