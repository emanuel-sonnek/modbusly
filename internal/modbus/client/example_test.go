package client_test

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
)

// The examples have no Output comment: they need a Modbus server at the
// address, so they are compiled but not run. The read and write methods
// are run against test servers in read_test.go and write_test.go.
func ExampleClient_ReadHoldingRegisters() {
	c, err := client.New(client.Config{Address: "192.0.2.10:502", UnitID: client.DefaultUnitID})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		log.Fatal(err)
	}

	// Addresses are zero-based: the registers a device manual numbers
	// 108-110 have the addresses 107-109 (APP §4.4).
	r, err := c.ReadHoldingRegisters(ctx, 107, 3)
	var exception *modbus.ExceptionError
	switch {
	case errors.As(err, &exception):
		fmt.Printf("server answered with exception %d (%v)\n", exception.Code, exception.Code)
		return
	case err != nil:
		log.Fatal(err)
	}
	for i, v := range r.Values {
		fmt.Printf("address %d: %d (0x%04X)\n", 107+i, v, v)
	}
}

func ExampleClient_ReadCoils() {
	c, err := client.New(client.Config{Address: "192.0.2.10:502", UnitID: client.DefaultUnitID})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		log.Fatal(err)
	}

	r, err := c.ReadCoils(ctx, 19, 19)
	if err != nil {
		log.Fatal(err)
	}
	for i, on := range r.Values {
		fmt.Printf("coil at address %d: %v\n", 19+i, on)
	}
	for _, d := range r.Deviations {
		fmt.Println("protocol deviation:", d)
	}
}

func ExampleClient_WriteMultipleRegisters() {
	c, err := client.New(client.Config{Address: "192.0.2.10:502", UnitID: client.DefaultUnitID})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		log.Fatal(err)
	}

	// Writes 0x000A and 0x0102 to the registers at addresses 1 and 2
	// (APP §6.12). The write is sent once and never repeated.
	r, err := c.WriteMultipleRegisters(ctx, 1, []uint16{0x000A, 0x0102})
	switch r.Outcome {
	case client.OutcomeConfirmed:
		fmt.Println("written")
	case client.OutcomeUnknown:
		// The request may have reached the device: read back before
		// deciding whether to write again.
		fmt.Println("outcome unknown:", err)
	default: // not sent, rejected, accepted
		fmt.Printf("%v: %v\n", r.Outcome, err)
	}
}
