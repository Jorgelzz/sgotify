package spotify

import (
	"testing"
	"time"
)

// Expired depende da hora de "agora". Para o teste dar o MESMO resultado hoje e
// daqui a um ano, ele usa expiredAt com um "agora" fixo, escolhido por nós.
func TestTokenExpiredAt(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		expiresAt time.Time
		want      bool
	}{
		{"vence daqui a 1 hora: válido", now.Add(time.Hour), false},
		{"vence daqui a 1 minuto: ainda válido", now.Add(time.Minute), false},
		{"vence dentro da margem (10 s): já conta como vencido", now.Add(10 * time.Second), true},
		{"um segundo ANTES do limite da margem: vencido", now.Add(expiryMargin - time.Second), true},
		{"exatamente no limite da margem: ainda válido", now.Add(expiryMargin), false},
		{"venceu agora: vencido", now, true},
		{"venceu há 1 hora: vencido", now.Add(-time.Hour), true},
		{"token zerado (nunca preenchido): vencido", time.Time{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := Token{AccessToken: "a", RefreshToken: "r", ExpiresAt: tt.expiresAt}

			if got := token.expiredAt(now); got != tt.want {
				t.Errorf("expiredAt(%v) = %v, esperado %v", tt.expiresAt.Sub(now), got, tt.want)
			}
		})
	}
}

// Expired() é só o expiredAt com o relógio real; aqui só conferimos os extremos,
// que não dependem de a hora exata.
func TestTokenExpired(t *testing.T) {
	if (Token{ExpiresAt: time.Now().Add(time.Hour)}).Expired() {
		t.Error("token que vence em 1 hora não deveria estar vencido")
	}
	if !(Token{ExpiresAt: time.Now().Add(-time.Hour)}).Expired() {
		t.Error("token que venceu há 1 hora deveria estar vencido")
	}
}
