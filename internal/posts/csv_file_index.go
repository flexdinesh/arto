package posts

import (
	"encoding/binary"
	"sort"
)

const csvCheckpointBytes = 16

// CSVIndex includes only counts and parser state at sparse offsets. Original
// cells stay in the blob, even when a single cell spans multiple checkpoints.
type CSVIndex struct {
	CSVStats
	checkpoints []CSVCursor
}

// AtOffset returns the closest preceding checkpoint, including an exact match.
func (i CSVIndex) AtOffset(offset int64) CSVCursor {
	return i.before(func(c CSVCursor) bool { return c.Offset > offset })
}

// Start returns a preceding checkpoint, which may be inside the target cell.
func (i CSVIndex) Start(record, field int) CSVCursor {
	return i.before(func(c CSVCursor) bool {
		return c.Record > record || c.Record == record && c.Field > field
	})
}

// StartOfField returns a checkpoint at or before the beginning of the cell.
func (i CSVIndex) StartOfField(record, field int) CSVCursor {
	return i.before(func(c CSVCursor) bool {
		return c.Record > record || c.Record == record &&
			(c.Field > field || c.Field == field && c.state != csvFieldStart)
	})
}

func (i CSVIndex) before(after func(CSVCursor) bool) CSVCursor {
	n := sort.Search(len(i.checkpoints), func(n int) bool { return after(i.checkpoints[n]) })
	if n == 0 {
		return csvBeginning
	}
	return i.checkpoints[n-1]
}

func (s CSVStats) valid(size int64) bool {
	headerRows := 0
	if s.HasHeader {
		headerRows = 1
	}
	return s.Records >= 1 && int64(s.Records) <= size &&
		s.Rows == s.Records-headerRows &&
		s.MaxColumns >= 1 && int64(s.MaxColumns) <= size+1 &&
		s.RaggedRecords >= 0 && s.RaggedRecords < s.Records &&
		s.FormulaCells >= 0 && int64(s.FormulaCells) <= size
}

func (d FileDescriptor) validCSVIndex() bool {
	if d.CSV == nil {
		// Pre-activation descriptors did not carry CSV preview metadata.
		return d.Format != FormatCSV || d.ValidationVersion == 1
	}
	i := d.CSV
	if d.Format != FormatCSV || d.ValidationVersion < 2 || !i.CSVStats.valid(d.SizeBytes) ||
		d.Rows != i.Rows || d.Lines < i.Records || len(i.checkpoints) != len(d.Checkpoints) {
		return false
	}
	previous := csvBeginning
	for n, c := range i.checkpoints {
		line := d.Checkpoints[n]
		if !c.valid() || c.Offset <= previous.Offset || c.Offset >= d.SizeBytes ||
			c.Line > d.Lines || c.Record < previous.Record || c.Record > i.Records || c.Record > c.Line ||
			c.Field > i.MaxColumns || (c.Record == previous.Record && c.Field < previous.Field) ||
			c.Offset != line.Offset || c.Line != line.Line || c.continued != line.Continued {
			return false
		}
		previous = c
	}
	return true
}

func packCSVCheckpoints(checkpoints []CSVCursor) []byte {
	if len(checkpoints) == 0 {
		return nil
	}
	data := make([]byte, 0, len(checkpoints)*csvCheckpointBytes)
	for _, c := range checkpoints {
		data = binary.BigEndian.AppendUint32(data, uint32(c.Offset))
		data = binary.BigEndian.AppendUint32(data, uint32(c.Line)|c.flags()<<29)
		data = binary.BigEndian.AppendUint32(data, uint32(c.Record))
		data = binary.BigEndian.AppendUint32(data, uint32(c.Field))
	}
	return data
}

func unpackCSVCheckpoints(data []byte) ([]CSVCursor, error) {
	if len(data) == 0 {
		return nil, nil
	}
	if len(data) > maxFileCheckpoints*csvCheckpointBytes || len(data)%csvCheckpointBytes != 0 {
		return nil, ErrFileStorage
	}
	checkpoints := make([]CSVCursor, 0, len(data)/csvCheckpointBytes)
	for len(data) > 0 {
		line := binary.BigEndian.Uint32(data[4:8])
		checkpoints = append(checkpoints, CSVCursor{
			Offset:    int64(binary.BigEndian.Uint32(data[0:4])),
			Line:      int(line & (1<<29 - 1)),
			Record:    int(binary.BigEndian.Uint32(data[8:12])),
			Field:     int(binary.BigEndian.Uint32(data[12:16])),
			state:     csvState(line >> 29 & 3),
			continued: line>>31 != 0,
		})
		data = data[csvCheckpointBytes:]
	}
	return checkpoints, nil
}
