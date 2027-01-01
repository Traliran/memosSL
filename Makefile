# SPDX-License-Identifier: GPL-3.0-or-later
# Copyright (C) 2026 Traliran

BINARY := memosSL
PREFIX ?= /usr/local
BINDIR := $(PREFIX)/bin
APPDIR := $(PREFIX)/share/applications
ICONDIR := $(PREFIX)/share/icons/hicolor/scalable/apps
DESKTOP := io.github.traliran.memossl.desktop
ICON := io.github.traliran.memossl.svg

.PHONY: all build install uninstall clean

all: build

build:
	go build -ldflags="-s -w" -o $(BINARY) .

install:
	@test -f $(BINARY) || $(MAKE) build
	install -Dm755 $(BINARY) $(DESTDIR)$(BINDIR)/$(BINARY)
	install -Dm644 data/$(DESKTOP) $(DESTDIR)$(APPDIR)/$(DESKTOP)
	install -Dm644 data/$(ICON) $(DESTDIR)$(ICONDIR)/$(ICON)

uninstall:
	rm -f $(DESTDIR)$(BINDIR)/$(BINARY)
	rm -f $(DESTDIR)$(APPDIR)/$(DESKTOP)
	rm -f $(DESTDIR)$(ICONDIR)/$(ICON)

clean:
	rm -f $(BINARY)
