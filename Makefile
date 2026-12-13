OUTPUT_PATH=bin
BINARY=hkp

VERSION=`git for-each-ref --sort=creatordate --format '%(refname)' refs/tags | tail -n 1 | sed 's/refs\/tags\/v\(.*\)/\1/g'`
BUILD_TIME=`date +%Y%m%d%H%M`

LDFLAGS=-ldflags "-X github.com/waynezhang/homekit-proxy/internal/cmd.Version=${VERSION} -X github.com/waynezhang/homekit-proxy/internal/cmd.Revision=${BUILD_TIME}"

all: build

build:
	@go build ${LDFLAGS} -o ${OUTPUT_PATH}/${BINARY} main.go

test:
	@go test ./...

# Rebuild web/app.css after changing classes in web/*.html. The built file is
# committed, so building the server needs no Node.js.
.PHONY: css
css:
	@npx --yes tailwindcss@3.4.17 -c tailwind.config.js -i web/tailwind.css -o web/app.css --minify

.PHONY: install
install:
	@go install ${LDFLAGS} ./...

.PHONY: clean
clean:
	@if [ -f ${OUTPUT_PATH}/${BINARY} ] ; then rm ${OUTPUT_PATH}/${BINARY} ; fi
