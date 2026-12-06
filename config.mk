# metrix version
APP = metrix
VERSION = 0.4.0

# paths
PREFIX ?= /usr/local
MANPREFIX = ${PREFIX}/share/man

# flags
GOFLAGS = -trimpath
# -s: disable symbol table
# -w: disable DWARF generation
# -X: inject version string
LDFLAGS = -s -w -X main.Version=${VERSION}

# compiler
GO = go
