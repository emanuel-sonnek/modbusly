package modbus

// functionInfo is the name and APP section of a public function code.
type functionInfo struct {
	name, section string
}

// functionInfos holds the public function codes of APP §5.1 with the
// section that defines each (APP §6.1–§6.19).
var functionInfos = map[FunctionCode]functionInfo{
	ReadCoils:                      {"Read Coils", "APP §6.1"},
	ReadDiscreteInputs:             {"Read Discrete Inputs", "APP §6.2"},
	ReadHoldingRegisters:           {"Read Holding Registers", "APP §6.3"},
	ReadInputRegisters:             {"Read Input Registers", "APP §6.4"},
	WriteSingleCoil:                {"Write Single Coil", "APP §6.5"},
	WriteSingleRegister:            {"Write Single Register", "APP §6.6"},
	0x07:                           {"Read Exception Status", "APP §6.7"},
	Diagnostics:                    {"Diagnostics", "APP §6.8"},
	0x0B:                           {"Get Comm Event Counter", "APP §6.9"},
	0x0C:                           {"Get Comm Event Log", "APP §6.10"},
	WriteMultipleCoils:             {"Write Multiple Coils", "APP §6.11"},
	WriteMultipleRegisters:         {"Write Multiple Registers", "APP §6.12"},
	0x11:                           {"Report Server ID", "APP §6.13"},
	ReadFileRecord:                 {"Read File Record", "APP §6.14"},
	WriteFileRecord:                {"Write File Record", "APP §6.15"},
	MaskWriteRegister:              {"Mask Write Register", "APP §6.16"},
	ReadWriteMultipleRegisters:     {"Read/Write Multiple Registers", "APP §6.17"},
	ReadFIFOQueue:                  {"Read FIFO Queue", "APP §6.18"},
	EncapsulatedInterfaceTransport: {"Encapsulated Interface Transport", "APP §6.19"},
}

// Name returns the APP name of a public request function code, for
// example "Read Holding Registers" for 0x03, or "" for any other code.
// An exception response code (request code + 0x80) has no name of its own.
func (fc FunctionCode) Name() string { return functionInfos[fc].name }

// Section returns the APP section that defines a public request function
// code, for example "APP §6.3", or "" for any other code.
func (fc FunctionCode) Section() string { return functionInfos[fc].section }
