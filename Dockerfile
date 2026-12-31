FROM golang:1.27-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /geopulse ./cmd/ && CGO_ENABLED=0 go build -o /metro ./cmd/metro

FROM build AS collector-build
RUN CGO_ENABLED=0 go build -o /ingest ./cmd/ingest

FROM alpine:3.24 AS local-collector
RUN apk add --no-cache ca-certificates python3 py3-httpx py3-beautifulsoup4 py3-lxml
WORKDIR /app
COPY --from=collector-build /ingest /ingest
COPY scraper/recovery.py scraper/listing_fields.py scraper/scrape_address.py ./scraper/
ENTRYPOINT ["/ingest", "collect", "--source", "address", "--live", "--local-compose"]

FROM local-collector AS rental-shadow
COPY scraper/commercial_detail.py scraper/scrape_bgproperties.py scraper/scrape_home2u.py scraper/scrape_sales.py scraper/scrape_imoti.py scraper/scrape_imot.py scraper/scrape_oblast.py scraper/sofia_oblast.txt ./scraper/
USER 65532:65532
ENTRYPOINT ["/ingest", "collect", "--live", "--shadow"]

FROM alpine:3.24
RUN apk add --no-cache ca-certificates python3 py3-httpx py3-beautifulsoup4 py3-lxml
COPY scraper/gallery.py scraper/location_evidence.py scraper/listing_fields.py scraper/commercial_detail.py scraper/scrape_address.py scraper/recovery.py /scraper/
COPY --from=build /geopulse /geopulse
COPY --from=build /metro /metro
EXPOSE 8080
CMD ["/geopulse"]
