// ORDEM DE CRIAÇÃO: 8ª (Etapa 8: música atual), depois do spotify/player.go.
//
// POR QUE EXISTE:
//
//	A camada onde mora a REGRA do sistema ("o que é a música atual", depois "o top
//	da semana", "a música do dia"). Ela NÃO sabe o que é HTTP (nem http.Request,
//	nem status code) e NÃO sabe como o Spotify ou o banco são chamados: só fala
//	com interfaces pequenas que declara. Assim se testa sem rede e sem banco.
package service

import "errors"

// ErrNoUser diz que a operação foi pedida sem dizer DE QUEM. Todo service de
// dados checa isso ANTES de qualquer consulta: uma consulta sem dono poderia
// devolver (ou gravar) dados de ninguém, ou de todos.
var ErrNoUser = errors.New("service: no user")
