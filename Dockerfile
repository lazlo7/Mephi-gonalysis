FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -o /gonalysis .

FROM scratch
COPY --from=build /gonalysis /gonalysis
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/gonalysis"]
