module github.com/kageos/kageos

go 1.27.5

// npm packages can ship Go files; keep them out of ./...
ignore ./web/node_modules

require github.com/pelletier/go-toml/v2 v2.4.3
