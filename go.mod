module github.com/emanuel-sonnek/modbusly

go 1.27.0

toolchain go1.27.5

// The frontend contains no Go code, but npm packages under web/node_modules
// may; keep them out of ./... patterns.
ignore ./web
