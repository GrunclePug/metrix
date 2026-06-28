# metrix - minimalist telemetry dashboard
# See LICENSE file for copyright and license details.

include config.mk

all: metrix

metrix:
	mkdir -p bin
	${GO} build ${GOFLAGS} -ldflags "${LDFLAGS}" -o bin/metrix ./cmd/metrix

clean:
	rm -rf bin/

install: metrix
	mkdir -p ${DESTDIR}${PREFIX}/bin
	cp -f bin/metrix ${DESTDIR}${PREFIX}/bin
	chmod 755 ${DESTDIR}${PREFIX}/bin/metrix

uninstall:
	rm -f ${DESTDIR}${PREFIX}/bin/metrix

build: metrix

.PHONY: all build clean install uninstall
