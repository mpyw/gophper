//go:build (darwin || freebsd) && !hostnet_portable

//declscope:namespace socket

package hostnet

const socketAddrHasLen = true

// Neither host has an option that needs code of its own.

func socketSetHostOption(int, socketOption, []byte) int32 { return errnoENOPROTOOPT }

func socketGetHostOption(int, socketOption) ([]byte, int32) { return nil, errnoENOPROTOOPT }

// socketHostProtocol is unknown: there is no SO_PROTOCOL.
func socketHostProtocol(int) int32 { return 0 }

var socketHostOnlyFlags []socketFlag
