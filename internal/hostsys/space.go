package hostsys

// diskSpace is what statvfs(2) tells of a file system: the size of a
// block, and how many there are, are free, and are for a user to take.
//
//declscope:shared // path.go
type diskSpace struct{ size, blocks, free, available uint64 }
