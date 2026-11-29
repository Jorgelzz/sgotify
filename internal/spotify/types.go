// ORDEM DE CRIAÇÃO: 8ª (Etapa 8: música atual), primeiro arquivo da etapa.
//
// POR QUE EXISTE:
//
//	O FORMATO das respostas do Spotify, separado do resto: structs com tags
//	json:"..." que o encoding/json preenche. Só declaramos os campos que usamos;
//	o que não declaramos é ignorado, e um campo ausente no JSON vira o valor zero.
package spotify

import "strings"

// Artist é um artista de uma faixa.
type Artist struct {
	Name string `json:"name"`
}

// Image é uma capa, em um dos tamanhos que o Spotify oferece.
type Image struct {
	URL    string `json:"url"`
	Height int    `json:"height"`
	Width  int    `json:"width"`
}

// Album é o álbum de uma faixa (o que usamos dele: o nome e as capas).
type Album struct {
	Name   string  `json:"name"`
	Images []Image `json:"images"`
}

// Track é uma faixa.
type Track struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	DurationMS int      `json:"duration_ms"`
	Artists    []Artist `json:"artists"`
	Album      Album    `json:"album"`
}

// ArtistNames junta os nomes dos artistas com ", ". Sem artista, devolve "".
// Nomes vazios são ignorados.
func (t Track) ArtistNames() string {
	names := make([]string, 0, len(t.Artists))
	for _, a := range t.Artists {
		if a.Name != "" {
			names = append(names, a.Name)
		}
	}
	return strings.Join(names, ", ")
}

// ImageURL devolve a capa do MEIO da lista (o Spotify manda da maior para a menor,
// e a do meio é um bom tamanho para mostrar). Sem nenhuma capa, devolve "".
func (t Track) ImageURL() string {
	imgs := t.Album.Images
	if len(imgs) == 0 { // sem esta checagem, imgs[len/2] estouraria com índice fora
		return ""
	}
	return imgs[len(imgs)/2].URL
}

// Playback é a resposta de "o que está tocando agora" (/me/player/currently-playing).
type Playback struct {
	IsPlaying  bool `json:"is_playing"`
	ProgressMS int  `json:"progress_ms"`
	// Type é "track", "episode", "ad" ou "unknown".
	Type string `json:"currently_playing_type"`
	// Item é a faixa. Ponteiro porque PODE SER NULO: anúncio, ou podcast (sem o
	// parâmetro additional_types o Spotify manda null). Quem usa precisa checar nil.
	Item *Track `json:"item"`
}
