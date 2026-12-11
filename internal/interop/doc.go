// Package interop holds Modbusly's interoperability tests: the Modbus TCP
// client of package client, over real TCP, against Modbus servers written
// independently of Modbusly (docs/compliance.md §10). The package
// has no other code.
//
// There are two suites, one per server, which share the fixture and the
// checks: PyModbus in pymodbus/ (build tag interop_pymodbus) and libmodbus
// in libmodbus/ (build tag interop_libmodbus). The tests need a running
// server, so plain go test ./... does not run them.
// scripts/interop-pymodbus.sh and scripts/interop-libmodbus.sh each build
// and start their server, wait until it answers, run its suite and remove
// the server; docs/testing.md explains the setup and the fixture.
package interop
