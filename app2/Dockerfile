FROM golang:alpine

WORKDIR /opt/app

COPY go.sum go.sum
COPY go.mod go.mod
RUN go mod download

COPY . .
RUN go install .
ENTRYPOINT /go/bin/app2

EXPOSE 8081
