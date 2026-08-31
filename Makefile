PREFIX ?= /usr/local
BINDIR = $(PREFIX)/bin
SYSTEMDDIR = /etc/systemd/system
CONFIGDIR = /etc/thermald-ng
CONFIGFILE = config.env

BINARY = thermald-ng
SERVICE = thermald-ng.service

# Git revision stamped into the binary; `--version` and the startup log
# report it so a deployed binary can be matched to a commit.
VERSION ?= $(shell git describe --always --dirty 2>/dev/null || echo unknown)

.PHONY: all build test install uninstall clean

all: build

build:
	go build -ldflags "-X main.version=$(VERSION)" -o $(BINARY) .

test:
	go vet ./...
	go test ./...

install:
	@echo "Installing $(BINARY) to $(BINDIR)..."
	install -d $(BINDIR)
	install -m 755 $(BINARY) $(BINDIR)/
	@echo "Installing $(SERVICE) to $(SYSTEMDDIR)..."
	install -d $(SYSTEMDDIR)
	install -m 644 $(SERVICE) $(SYSTEMDDIR)/
	@echo "Installing $(CONFIGFILE) to $(CONFIGDIR)..."
	install -d $(CONFIGDIR)
	install -m 644 $(CONFIGFILE) $(CONFIGDIR)/
	@echo "Installation complete."
	@echo ""
	@echo "To enable and start the service:"
	@echo "  sudo systemctl daemon-reload"
	@echo "  sudo systemctl enable $(BINARY)"
	@echo "  sudo systemctl start $(BINARY)"
	@echo ""
	@echo "To view logs:"
	@echo "  sudo journalctl -u $(BINARY) -f"

uninstall:
	@echo "Removing $(BINARY) from $(BINDIR)..."
	rm -f $(BINDIR)/$(BINARY)
	@echo "Removing $(SERVICE) from $(SYSTEMDDIR)..."
	rm -f $(SYSTEMDDIR)/$(SERVICE)
	@echo "Checking config file..."
	@if [ -f $(CONFIGDIR)/$(CONFIGFILE) ]; then \
		read -p "Remove config file $(CONFIGDIR)/$(CONFIGFILE)? (y/N): " answer; \
		if [ "$$answer" = "y" ] || [ "$$answer" = "Y" ]; then \
			rm -rf $(CONFIGDIR); \
			echo "Config removed."; \
		else \
			echo "Config kept."; \
		fi; \
	else \
		echo "Config file not found."; \
	fi
	@echo "Uninstallation complete."

clean:
	rm -f $(BINARY)