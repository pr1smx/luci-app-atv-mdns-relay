BINARY := atv-mdns-relay
LDFLAGS := -s -w
DIST := dist

.PHONY: build build-all clean

build:
	mkdir -p $(DIST)
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/$(BINARY) ./cmd/atv-mdns-relay

build-all:
	mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/$(BINARY)-linux-arm64 ./cmd/atv-mdns-relay
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/$(BINARY)-linux-amd64 ./cmd/atv-mdns-relay
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/$(BINARY)-linux-armv7 ./cmd/atv-mdns-relay
	CGO_ENABLED=0 GOOS=linux GOARCH=mipsle GOMIPS=softfloat go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/$(BINARY)-linux-mipsle ./cmd/atv-mdns-relay
	CGO_ENABLED=0 GOOS=linux GOARCH=mips GOMIPS=softfloat go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST)/$(BINARY)-linux-mips ./cmd/atv-mdns-relay

clean:
	rm -rf $(DIST)
