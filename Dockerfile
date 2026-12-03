# Ajuste GO_VERSION para a mesma versao declarada no seu go.mod
ARG GO_VERSION=1.23

FROM golang:${GO_VERSION}-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# timetzdata embute o banco de fusos horarios no binario (o calculo diario depende dele)
RUN CGO_ENABLED=0 go build -trimpath -tags timetzdata -ldflags="-s -w" -o /out/sgotify .

# Imagem final minima, sem shell e rodando sem root. Ja inclui certificados TLS (chamadas ao Spotify).
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/sgotify /sgotify
EXPOSE 8080
ENTRYPOINT ["/sgotify"]