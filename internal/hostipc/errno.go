package hostipc

// WASI errno values that only System V IPC needs, as wasi-libc numbers them.
//
//declscope:shared // every kind of object returns them
const (
	errnoE2BIG  int32 = 1
	errnoEEXIST int32 = 20
	errnoEFAULT int32 = 21
	errnoEFBIG  int32 = 22
	errnoEIDRM  int32 = 24
	errnoENOMEM int32 = 48
	errnoENOMSG int32 = 49
	errnoENOSPC int32 = 51
	errnoERANGE int32 = 68
)
