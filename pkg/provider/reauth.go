package provider

// Reconnexion en cours de route.
//
// La session Slack (cookie « dbd » surtout, signé avec l'heure et l'adresse IP)
// expire, et tombe aussi dès que l'adresse IP change (bureau, maison, VPN). Le
// serveur savait déjà se rafraîchir au démarrage ; ici, il le fait aussi quand
// un outil se fait refuser en cours de route : il relance AuthRefreshFunc
// (fenêtre Chrome ~15 s depuis le profil gardé, sans SSO tant qu'il est
// connecté), reconstruit le client avec la nouvelle session et le remplace à
// chaud. Le middleware du serveur rejoue ensuite l'appel une fois.

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/slack-go/slack"
)

// reauthCooldown : après un rafraîchissement raté, on n'en relance pas d'autre
// avant ce délai, pour ne pas ouvrir une fenêtre à chaque appel quand le profil
// Chrome lui-même est déconnecté (seul le SSO peut alors réparer).
const reauthCooldown = 2 * time.Minute

// Codes d'erreur Slack qui signifient « session refusée ».
var authErrorCodes = map[string]bool{
	"invalid_auth":  true,
	"not_authed":    true,
	"token_revoked": true,
	"token_expired": true,
}

// Marqueurs textuels des mêmes refus, quand l'erreur a perdu son type en route
// (formatée en texte par un handler, ou venue du client edge).
var authErrorMarkers = []string{"403 forbidden", "401 unauthorized", "invalid_auth", "not_authed", "token_revoked", "token_expired"}

// IsAuthError dit si une erreur Slack signifie que la session est refusée.
func IsAuthError(err error) bool {
	if err == nil {
		return false
	}
	var sc slack.StatusCodeError
	if errors.As(err, &sc) && (sc.Code == 401 || sc.Code == 403) {
		return true
	}
	var se slack.SlackErrorResponse
	if errors.As(err, &se) && authErrorCodes[se.Err] {
		return true
	}
	return IsAuthErrorText(err.Error())
}

// IsAuthErrorText fait le même diagnostic sur un message d'erreur.
func IsAuthErrorText(s string) bool {
	s = strings.ToLower(s)
	for _, m := range authErrorMarkers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func (ap *ApiProvider) api() SlackAPI {
	ap.clientMu.RLock()
	defer ap.clientMu.RUnlock()
	return ap.client
}

func (ap *ApiProvider) setClient(c SlackAPI) {
	ap.clientMu.Lock()
	ap.client = c
	ap.clientMu.Unlock()
}

// Reauthenticate renouvelle la session Slack après un refus. failedAt est
// l'instant où l'appel refusé a commencé : si une autre requête a déjà renouvelé
// la session depuis, il n'y a rien à refaire, l'appelant peut rejouer. Un seul
// rafraîchissement à la fois ; après un échec, aucun nouvel essai pendant
// reauthCooldown.
func (ap *ApiProvider) Reauthenticate(failedAt time.Time) error {
	ap.reauthMu.Lock()
	defer ap.reauthMu.Unlock()

	if ap.lastReauthOK && ap.lastReauth.After(failedAt) {
		return nil
	}
	if !ap.lastReauthOK && !ap.lastReauth.IsZero() && time.Since(ap.lastReauth) < reauthCooldown {
		return fmt.Errorf("rafraîchissement déjà tenté il y a moins de %s, sans succès", reauthCooldown)
	}
	if AuthRefreshFunc == nil {
		return errors.New("pas de rafraîchissement automatique pour cette session (jeton fourni à la main)")
	}

	err := ap.reauthenticateLocked()
	ap.lastReauth = time.Now()
	ap.lastReauthOK = err == nil
	return err
}

func (ap *ApiProvider) reauthenticateLocked() error {
	if err := AuthRefreshFunc(); err != nil {
		return fmt.Errorf("rafraîchissement de la session : %w", err)
	}
	np, err := buildXOXCAuth(os.Getenv("SLACK_MCP_XOXC_TOKEN"), os.Getenv("SLACK_MCP_XOXD_TOKEN"))
	if err != nil {
		return fmt.Errorf("lecture de la nouvelle session : %w", err)
	}
	client, err := NewMCPSlackClient(np, ap.logger)
	if err != nil {
		return fmt.Errorf("nouvelle session refusée par Slack : %w", err)
	}
	ap.setClient(client)
	return nil
}
