package spotify

import (
	"encoding/json"
	"testing"
)

func artists(names ...string) []Artist {
	out := make([]Artist, len(names))
	for i, n := range names {
		out[i] = Artist{Name: n}
	}
	return out
}

func images(urls ...string) []Image {
	out := make([]Image, len(urls))
	for i, u := range urls {
		out[i] = Image{URL: u}
	}
	return out
}

// Os nomes dos artistas, separados por ", ". Sem artista, texto vazio (nunca pânico).
func TestArtistNames(t *testing.T) {
	tests := []struct {
		name string
		in   []Artist
		want string
	}{
		{"nenhum", nil, ""},
		{"lista vazia", []Artist{}, ""},
		{"um", artists("Daft Punk"), "Daft Punk"},
		{"três", artists("A", "B", "C"), "A, B, C"},
		{"nome vazio no meio é ignorado", artists("A", "", "B"), "A, B"},
		{"só nomes vazios", artists("", ""), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (Track{Artists: tt.in}).ArtistNames(); got != tt.want {
				t.Errorf("ArtistNames() = %q, esperado %q", got, tt.want)
			}
		})
	}
}

// A imagem do MEIO (o Spotify manda da maior para a menor: a do meio é um bom
// tamanho para mostrar). Sem imagem, texto vazio (nunca pânico por índice).
func TestImageURL(t *testing.T) {
	tests := []struct {
		name string
		in   []Image
		want string
	}{
		{"nenhuma", nil, ""},
		{"lista vazia", []Image{}, ""},
		{"uma", images("u0"), "u0"},
		{"duas: a segunda (índice len/2)", images("u0", "u1"), "u1"},
		{"três: a do meio", images("u0", "u1", "u2"), "u1"},
		{"cinco: a do meio", images("u0", "u1", "u2", "u3", "u4"), "u2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			track := Track{Album: Album{Images: tt.in}}
			if got := track.ImageURL(); got != tt.want {
				t.Errorf("ImageURL() = %q, esperado %q", got, tt.want)
			}
		})
	}
}

// O formato REAL da resposta do Spotify (com muitos campos que não usamos) é
// lido sem erro, e só os campos que declaramos são preenchidos.
func TestPlaybackDecodesTheSpotifyFormat(t *testing.T) {
	const body = `{
		"timestamp": 1700000000000,
		"context": {"type": "playlist", "uri": "spotify:playlist:x"},
		"progress_ms": 12345,
		"is_playing": true,
		"currently_playing_type": "track",
		"actions": {"disallows": {"resuming": true}},
		"item": {
			"id": "track-1",
			"name": "Get Lucky",
			"duration_ms": 369000,
			"explicit": false,
			"popularity": 80,
			"artists": [{"id": "a1", "name": "Daft Punk", "href": "x"}, {"id": "a2", "name": "Pharrell Williams"}],
			"album": {
				"name": "Random Access Memories",
				"release_date": "2013-05-17",
				"images": [
					{"url": "https://i.scdn.co/big", "height": 640, "width": 640},
					{"url": "https://i.scdn.co/mid", "height": 300, "width": 300},
					{"url": "https://i.scdn.co/small", "height": 64, "width": 64}
				]
			}
		}
	}`

	var pb Playback
	if err := json.Unmarshal([]byte(body), &pb); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	if !pb.IsPlaying || pb.ProgressMS != 12345 || pb.Type != "track" {
		t.Errorf("campos do topo = %+v", pb)
	}
	if pb.Item == nil {
		t.Fatal("Item deveria estar preenchido")
	}
	if pb.Item.ID != "track-1" || pb.Item.Name != "Get Lucky" || pb.Item.DurationMS != 369000 {
		t.Errorf("faixa = %+v", pb.Item)
	}
	if got := pb.Item.ArtistNames(); got != "Daft Punk, Pharrell Williams" {
		t.Errorf("ArtistNames() = %q", got)
	}
	if pb.Item.Album.Name != "Random Access Memories" {
		t.Errorf("álbum = %q", pb.Item.Album.Name)
	}
	if got := pb.Item.ImageURL(); got != "https://i.scdn.co/mid" {
		t.Errorf("ImageURL() = %q, esperado a imagem do meio", got)
	}
}

// "item": null (anúncio, podcast sem additional_types) e item ausente dão Item nil.
func TestPlaybackWithoutItem(t *testing.T) {
	for _, body := range []string{
		`{"is_playing": true, "item": null, "currently_playing_type": "ad"}`,
		`{"is_playing": true, "currently_playing_type": "episode"}`,
		`{}`,
	} {
		var pb Playback
		if err := json.Unmarshal([]byte(body), &pb); err != nil {
			t.Fatalf("Unmarshal(%s): %v", body, err)
		}
		if pb.Item != nil {
			t.Errorf("Item deveria ser nil para %s, veio %+v", body, pb.Item)
		}
	}
}
