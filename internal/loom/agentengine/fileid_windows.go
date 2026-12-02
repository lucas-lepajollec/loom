//go:build windows

package agentengine

import "os"

func fileID(st os.FileInfo) uint64 { return uint64(st.ModTime().UnixNano()) ^ uint64(st.Size()) }
