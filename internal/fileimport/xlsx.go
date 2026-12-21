package fileimport

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// parseXLSX reads the first worksheet of an .xlsx workbook using only the
// standard library. An .xlsx file is a zip of XML parts: shared strings live in
// xl/sharedStrings.xml and cells in xl/worksheets/sheetN.xml. We read the
// lowest-numbered worksheet (the first sheet in the common case) and resolve
// shared-string and inline-string cells to their text.
func parseXLSX(filename string, data []byte) (*Dataset, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("fileimport: open xlsx: %w", err)
	}

	var sharedXML, sheetXML []byte
	sheetName := ""
	for _, f := range zr.File {
		switch {
		case f.Name == "xl/sharedStrings.xml":
			if sharedXML, err = readZip(f); err != nil {
				return nil, err
			}
		case strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".xml"):
			if sheetName == "" || f.Name < sheetName {
				sheetName = f.Name
			}
		}
	}
	if sheetName == "" {
		return nil, errors.New("fileimport: no worksheet found in xlsx")
	}
	for _, f := range zr.File {
		if f.Name == sheetName {
			if sheetXML, err = readZip(f); err != nil {
				return nil, err
			}
			break
		}
	}

	shared, err := parseSharedStrings(sharedXML)
	if err != nil {
		return nil, err
	}
	header, rows, truncated, err := parseSheet(sheetXML, shared)
	if err != nil {
		return nil, err
	}
	if len(header) == 0 {
		return nil, ErrEmpty
	}
	return buildDataset(datasetName(filename), header, rows, truncated), nil
}

func readZip(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("fileimport: open %s: %w", f.Name, err)
	}
	defer rc.Close()
	// Bound decompressed size to guard against zip bombs.
	b, err := io.ReadAll(io.LimitReader(rc, 256<<20))
	if err != nil {
		return nil, fmt.Errorf("fileimport: read %s: %w", f.Name, err)
	}
	return b, nil
}

// parseSharedStrings reads the <sst> table; each <si> yields one string, with
// its text being the concatenation of all descendant <t> elements (rich text).
func parseSharedStrings(data []byte) ([]string, error) {
	if len(data) == 0 {
		return nil, nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	var out []string
	var cur strings.Builder
	inSI, inT := false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("fileimport: parse sharedStrings: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI, cur = true, strings.Builder{}
			case "t":
				inT = true
			}
		case xml.CharData:
			if inSI && inT {
				cur.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "si":
				out = append(out, cur.String())
				inSI = false
			}
		}
	}
	return out, nil
}

// parseSheet reads <sheetData>, returning the first row as the header and the
// rest as string cells aligned by column letter (gaps filled with "").
func parseSheet(data []byte, shared []string) (header []string, rows [][]string, truncated bool, err error) {
	dec := xml.NewDecoder(bytes.NewReader(data))

	type cell struct {
		col int
		val string
	}
	var rowCells []cell
	var cellRef, cellType string
	var cur strings.Builder
	inV, inT := false, false

	flushRow := func() {
		maxCol := -1
		for _, c := range rowCells {
			if c.col > maxCol {
				maxCol = c.col
			}
		}
		line := make([]string, maxCol+1)
		for _, c := range rowCells {
			line[c.col] = c.val
		}
		if header == nil {
			header = line
		} else if !truncated {
			if len(rows) >= MaxRows {
				truncated = true
			} else {
				rows = append(rows, line)
			}
		}
		rowCells = nil
	}

	for {
		tok, e := dec.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, nil, false, fmt.Errorf("fileimport: parse sheet: %w", e)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "c":
				cellRef, cellType = "", ""
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "r":
						cellRef = a.Value
					case "t":
						cellType = a.Value
					}
				}
			case "v":
				inV, cur = true, strings.Builder{}
			case "t":
				inT, cur = true, strings.Builder{}
			}
		case xml.CharData:
			if inV || inT {
				cur.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
				val := cur.String()
				if cellType == "s" { // shared-string index
					if idx, e := strconv.Atoi(strings.TrimSpace(val)); e == nil && idx >= 0 && idx < len(shared) {
						val = shared[idx]
					}
				}
				rowCells = append(rowCells, cell{col: colIndex(cellRef), val: val})
			case "t":
				inT = false
				if cellType == "inlineStr" || cellType == "str" {
					rowCells = append(rowCells, cell{col: colIndex(cellRef), val: cur.String()})
				}
			case "row":
				flushRow()
			}
		}
	}
	return header, rows, truncated, nil
}

// colIndex converts a cell reference like "AB12" to a 0-based column index. An
// unparseable reference appends to the end (returns a large sort-stable value is
// avoided; we fall back to 0).
func colIndex(ref string) int {
	letters := ref
	for i := 0; i < len(ref); i++ {
		if ref[i] >= '0' && ref[i] <= '9' {
			letters = ref[:i]
			break
		}
	}
	letters = strings.ToUpper(letters)
	idx := 0
	for i := 0; i < len(letters); i++ {
		c := letters[i]
		if c < 'A' || c > 'Z' {
			return 0
		}
		idx = idx*26 + int(c-'A'+1)
	}
	if idx == 0 {
		return 0
	}
	return idx - 1
}
