BINARY := memosSL
PREFIX ?= /usr/local
BINDIR := $(PREFIX)/bin

.PHONY: all build install uninstall clean

all: build

build:
	go build -ldflags="-s -w" -o $(BINARY) .

install: build
	install -Dm755 $(BINARY) $(DESTDIR)$(BINDIR)/$(BINARY)

uninstall:
	rm -f $(DESTDIR)$(BINDIR)/$(BINARY)

clean:
	rm -f $(BINARY)
