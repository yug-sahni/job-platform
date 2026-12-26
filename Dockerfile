# Step 1: build the programs
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/ ./cmd/...

# Step 2: copy only the finished programs into a small image
FROM alpine:3.23
COPY --from=build /out/ /usr/local/bin/
RUN mkdir /data && chown nobody /data
USER nobody
CMD ["api"]