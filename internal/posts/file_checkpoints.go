package posts

import "encoding/binary"

const (
	fileCheckpointStride = 64 * 1024
	maxFileCheckpoints   = MaxTextFileBytes / fileCheckpointStride
	checkpointBytes      = 8
	checkpointContinued  = 1 << 31
)

// FileCheckpoint anchors indexed traversal. Offset is a UTF-8 boundary outside
// a CRLF pair, and Line is the 1-based logical line containing that byte.
// Continued identifies an anchor inside a line. Byte zero is implicit.
type FileCheckpoint struct {
	Line      int
	Offset    int64
	Continued bool
}

func (d FileDescriptor) validCheckpoints() bool {
	if len(d.Checkpoints) > maxFileCheckpoints || (len(d.Checkpoints) != 0 && !d.Format.IsReadableFile()) {
		return false
	}
	var previous FileCheckpoint
	for _, cp := range d.Checkpoints {
		if cp.Line < 1 || cp.Line > d.Lines || cp.Line < previous.Line ||
			cp.Offset <= previous.Offset || cp.Offset >= d.SizeBytes {
			return false
		}
		previous = cp
	}
	return true
}

func packCheckpoints(checkpoints []FileCheckpoint) []byte {
	if len(checkpoints) == 0 {
		return nil
	}
	data := make([]byte, 0, len(checkpoints)*checkpointBytes)
	for _, cp := range checkpoints {
		line := uint32(cp.Line)
		if cp.Continued {
			line |= checkpointContinued
		}
		data = binary.BigEndian.AppendUint32(data, line)
		data = binary.BigEndian.AppendUint32(data, uint32(cp.Offset))
	}
	return data
}

func unpackCheckpoints(data []byte) ([]FileCheckpoint, error) {
	if len(data) == 0 {
		return nil, nil
	}
	if len(data) > maxFileCheckpoints*checkpointBytes || len(data)%checkpointBytes != 0 {
		return nil, ErrFileStorage
	}
	checkpoints := make([]FileCheckpoint, 0, len(data)/checkpointBytes)
	for i := 0; i < len(data); i += checkpointBytes {
		line := binary.BigEndian.Uint32(data[i : i+4])
		checkpoints = append(checkpoints, FileCheckpoint{
			Line: int(line &^ checkpointContinued), Offset: int64(binary.BigEndian.Uint32(data[i+4 : i+8])),
			Continued: line&checkpointContinued != 0,
		})
	}
	return checkpoints, nil
}
