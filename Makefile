APP         := clash-node-probe
DIST_DIR    := dist
VERSION     ?= $(shell git describe --tags --exact-match 2>/dev/null || tr -d '[:space:]' < VERSION 2>/dev/null || echo v1.0.0)
GITHUB_REPO ?= $(shell git remote get-url origin 2>/dev/null | sed -E 's|^https?://github\.com/||; s|^git@github\.com:||; s|\.git$$||' | grep '/' || true)
LDFLAGS     := -s -w -X main.AppVersion=$(VERSION) -X main.GitHubRepo=$(GITHUB_REPO)
GOFLAGS     := -trimpath -ldflags="$(LDFLAGS)"
UPX         := upx
UPXFLAGS    := --best --lzma

.PHONY: all fmt test vet check build build-darwin build-linux build-windows build-all clean check-upx

all: build

fmt:
	gofmt -w . && test -z "$$(gofmt -l .)"

test:
	go test -race -v ./...

vet:
	go vet ./...

check: fmt vet test

$(DIST_DIR):
	mkdir -p $(DIST_DIR)

check-upx:
	@command -v $(UPX) >/dev/null 2>&1 || (echo "错误: 未安装 upx，macOS 可执行 brew install upx" && exit 1)

build: $(DIST_DIR)
	go build $(GOFLAGS) -o $(DIST_DIR)/$(APP) .

build-darwin: $(DIST_DIR)
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build $(GOFLAGS) -o $(DIST_DIR)/$(APP)-darwin-arm64 .
	GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build $(GOFLAGS) -o $(DIST_DIR)/$(APP)-darwin-amd64 .

build-linux: $(DIST_DIR) check-upx
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build $(GOFLAGS) -o $(DIST_DIR)/$(APP)-linux-amd64 .
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build $(GOFLAGS) -o $(DIST_DIR)/$(APP)-linux-arm64 .
	$(UPX) $(UPXFLAGS) $(DIST_DIR)/$(APP)-linux-amd64 $(DIST_DIR)/$(APP)-linux-arm64
	$(UPX) -t $(DIST_DIR)/$(APP)-linux-amd64 $(DIST_DIR)/$(APP)-linux-arm64

build-windows: $(DIST_DIR) check-upx
	GOOS=windows GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 go build $(GOFLAGS) -o $(DIST_DIR)/$(APP)-windows-amd64.exe .
	GOOS=windows GOARCH=arm64 CGO_ENABLED=0 go build $(GOFLAGS) -o $(DIST_DIR)/$(APP)-windows-arm64.exe .
	$(UPX) $(UPXFLAGS) $(DIST_DIR)/$(APP)-windows-amd64.exe $(DIST_DIR)/$(APP)-windows-arm64.exe
	$(UPX) -t $(DIST_DIR)/$(APP)-windows-amd64.exe $(DIST_DIR)/$(APP)-windows-arm64.exe

build-all: build build-darwin build-linux build-windows
	@ls -lh $(DIST_DIR)

clean:
	rm -rf $(DIST_DIR)
