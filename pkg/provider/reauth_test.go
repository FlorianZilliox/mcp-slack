package provider

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/slack-go/slack"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
)

func TestUnitIsAuthError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"403 typée", slack.StatusCodeError{Code: 403, Status: "403 Forbidden"}, true},
		{"401 typée", slack.StatusCodeError{Code: 401, Status: "401 Unauthorized"}, true},
		{"429 n'est pas un refus de session", slack.StatusCodeError{Code: 429, Status: "429 Too Many Requests"}, false},
		{"500", slack.StatusCodeError{Code: 500, Status: "500 Internal Server Error"}, false},
		{"invalid_auth typée", slack.SlackErrorResponse{Err: "invalid_auth"}, true},
		{"not_authed typée", slack.SlackErrorResponse{Err: "not_authed"}, true},
		{"channel_not_found", slack.SlackErrorResponse{Err: "channel_not_found"}, false},
		{"403 enveloppée", fmt.Errorf("historique : %w", slack.StatusCodeError{Code: 403, Status: "403 Forbidden"}), true},
		{"403 en texte seul", errors.New("slack server error: 403 Forbidden"), true},
		{"erreur quelconque", errors.New("context deadline exceeded"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, IsAuthError(c.err))
		})
	}
}

func TestUnitReauthenticate(t *testing.T) {
	orig := AuthRefreshFunc
	t.Cleanup(func() { AuthRefreshFunc = orig })

	t.Run("sans fonction de rafraîchissement : erreur claire", func(t *testing.T) {
		AuthRefreshFunc = nil
		ap := &ApiProvider{logger: zap.NewNop()}
		assert.Error(t, ap.Reauthenticate(time.Now()))
	})

	t.Run("échec puis délai : une seule tentative", func(t *testing.T) {
		appels := 0
		AuthRefreshFunc = func() error { appels++; return errors.New("profil déconnecté") }
		ap := &ApiProvider{logger: zap.NewNop()}
		assert.Error(t, ap.Reauthenticate(time.Now()))
		assert.Error(t, ap.Reauthenticate(time.Now()))
		assert.Equal(t, 1, appels, "pas de nouvelle fenêtre pendant le délai")
	})

	t.Run("échec ancien : on retente", func(t *testing.T) {
		appels := 0
		AuthRefreshFunc = func() error { appels++; return errors.New("profil déconnecté") }
		ap := &ApiProvider{logger: zap.NewNop(), lastReauth: time.Now().Add(-reauthCooldown - time.Second)}
		assert.Error(t, ap.Reauthenticate(time.Now()))
		assert.Equal(t, 1, appels)
	})

	t.Run("déjà renouvelée par une autre requête : rien à refaire", func(t *testing.T) {
		appels := 0
		AuthRefreshFunc = func() error { appels++; return nil }
		debut := time.Now().Add(-5 * time.Second)
		ap := &ApiProvider{logger: zap.NewNop(), lastReauth: time.Now(), lastReauthOK: true}
		assert.NoError(t, ap.Reauthenticate(debut))
		assert.Equal(t, 0, appels)
	})
}
