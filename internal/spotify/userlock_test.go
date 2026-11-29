package spotify

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// within roda f e falha o teste se ela não terminar a tempo (em vez de travar
// a suíte inteira).
func within(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s: não terminou em %v (travado?)", what, d)
	}
}

// notDone confere que f AINDA não terminou depois de um tempo: é a prova de que
// ela está esperando.
func notDone(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
		t.Fatalf("%s: terminou, mas deveria estar esperando", what)
	case <-time.After(60 * time.Millisecond):
	}
}

// O MESMO usuário é atendido um por vez: o segundo espera o primeiro soltar.
func TestUserLocksSameUserWaits(t *testing.T) {
	var l userLocks
	unlock, err := l.lock(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}

	got := make(chan struct{})
	go func() {
		u, err := l.lock(context.Background(), "ana")
		if err == nil {
			u()
		}
		close(got)
	}()

	notDone(t, got, "segundo lock do mesmo usuário")
	unlock()
	within(t, 2*time.Second, "segundo lock depois do unlock", func() { <-got })
}

// Usuários DIFERENTES não se atrapalham: o cadeado de uma pessoa não segura a outra.
func TestUserLocksDifferentUsersDoNotBlock(t *testing.T) {
	var l userLocks
	unlockAna, err := l.lock(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}
	defer unlockAna()

	within(t, 2*time.Second, "lock de outro usuário com a Ana segurando", func() {
		unlockBia, err := l.lock(context.Background(), "bia")
		if err != nil {
			t.Error(err)
			return
		}
		unlockBia()
	})
}

// Quem espera pode DESISTIR: se o ctx for cancelado, volta com o erro do ctx, sem
// ficar preso até o dono soltar (o sync.Mutex não sabe fazer isso).
func TestUserLocksWaiterGivesUpWhenContextEnds(t *testing.T) {
	var l userLocks
	unlock, err := l.lock(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		u, err := l.lock(ctx, "ana")
		if err == nil {
			u()
		}
		result <- err
	}()

	time.Sleep(30 * time.Millisecond)
	cancel()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("erro = %v, esperado context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("o lock não desistiu quando o ctx foi cancelado")
	}
}

// Quem desistiu NÃO deixa o cadeado preso: depois que o dono solta, o usuário
// pode ser atendido de novo.
func TestUserLocksGivingUpDoesNotLeakTheLock(t *testing.T) {
	var l userLocks
	unlock, _ := l.lock(context.Background(), "ana")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := l.lock(ctx, "ana"); err == nil {
		t.Fatal("deveria ter desistido por timeout")
	}

	unlock()

	within(t, 2*time.Second, "lock depois de alguém desistir", func() {
		u, err := l.lock(context.Background(), "ana")
		if err != nil {
			t.Error(err)
			return
		}
		u()
	})
}

// Com o ctx JÁ cancelado e o cadeado livre, não há o que esperar: ainda assim vale
// um erro claro? Aqui o contrato é: ctx cancelado nunca adquire o cadeado.
func TestUserLocksCanceledContextNeverAcquires(t *testing.T) {
	var l userLocks
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	u, err := l.lock(ctx, "ana")

	if err == nil {
		u()
		t.Fatal("um ctx já cancelado não deveria adquirir o cadeado")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("erro = %v, esperado context.Canceled", err)
	}
}

// Muitas goroutines disputando os mesmos usuários: exclusão mútua de verdade (por
// usuário, no máximo uma dentro da seção crítica) e nenhum pânico.
func TestUserLocksMutualExclusionPerUser(t *testing.T) {
	var l userLocks
	var mu sync.Mutex
	inside := map[string]int{}
	var wg sync.WaitGroup

	for _, id := range []string{"ana", "bia", "cris"} {
		for i := 0; i < 20; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				unlock, err := l.lock(context.Background(), id)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				inside[id]++
				if inside[id] > 1 {
					t.Errorf("duas goroutines de %s na seção crítica", id)
				}
				mu.Unlock()
				time.Sleep(time.Millisecond)
				mu.Lock()
				inside[id]--
				mu.Unlock()
				unlock()
			}()
		}
	}
	within(t, 10*time.Second, "disputa pelos cadeados", wg.Wait)
}
