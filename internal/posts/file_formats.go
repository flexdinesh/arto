package posts

// IsReadableFile reports whether the format has a shipped stored-file reader.
func (f Format) IsReadableFile() bool {
	return f.IsTextSnapshot() || f == FormatJSON || f == FormatCSV || f == FormatImage
}

// FileValidator returns the shared check and save validator for an active file format.
func (f Format) FileValidator() FileValidator {
	switch f {
	case FormatTXT:
		return ValidateTXT
	case FormatLog:
		return ValidateLog
	case FormatJSON:
		return ValidateJSON
	case FormatCSV:
		return ValidateCSV
	case FormatImage:
		return ValidateImage
	default:
		return nil
	}
}
