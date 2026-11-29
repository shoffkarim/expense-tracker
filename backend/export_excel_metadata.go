package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
)

// Excelize writes the array formula itself. Excel uses this OOXML metadata to
// distinguish a spill formula from a fixed legacy array (including 1-cell arrays).
const dynamicArrayMetadata = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<metadata xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:xda="http://schemas.microsoft.com/office/spreadsheetml/2017/dynamicarray">
<metadataTypes count="1"><metadataType name="XLDAPR" minSupportedVersion="120000" copy="1" pasteAll="1" pasteValues="1" merge="1" splitFirst="1" rowColShift="1" clearFormats="1" clearComments="1" assign="1" coerce="1" cellMeta="1"/></metadataTypes>
<futureMetadata name="XLDAPR" count="1"><bk><extLst><ext uri="{bdbb8cdc-fa1e-496e-a857-3c3f30c029c3}"><xda:dynamicArrayProperties fDynamic="1" fCollapsed="0"/></ext></extLst></bk></futureMetadata>
<cellMetadata count="1"><bk><rc t="1" v="0"/></bk></cellMetadata></metadata>`

func addExcelArrayMetadata(ctx context.Context, source []byte, arrays map[string][]string) ([]byte, error) {
	if len(arrays) == 0 {
		return source, nil
	}
	reader, err := zip.NewReader(bytes.NewReader(source), int64(len(source)))
	if err != nil {
		return nil, err
	}
	var result bytes.Buffer
	writer := zip.NewWriter(&result)
	for _, file := range reader.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cells := arrays[file.Name]
		if len(cells) == 0 && file.Name != "[Content_Types].xml" && file.Name != "xl/_rels/workbook.xml.rels" {
			if err := writer.Copy(file); err != nil {
				return nil, err
			}
			continue
		}
		content, err := readExcelPart(file)
		if err != nil {
			return nil, err
		}
		switch file.Name {
		case "[Content_Types].xml":
			content = strings.Replace(content, "</Types>", `<Override PartName="/xl/metadata.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheetMetadata+xml"/></Types>`, 1)
		case "xl/_rels/workbook.xml.rels":
			content = strings.Replace(content, "</Relationships>", `<Relationship Id="rIdDynamicArrayMetadata" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sheetMetadata" Target="metadata.xml"/></Relationships>`, 1)
		default:
			// Rewrite this worksheet in one pass even when it has many formulas.
			anchors := make(map[string]bool, len(cells))
			for _, cell := range cells {
				anchors[cell] = true
			}
			content = markExcelArrayCells(content, anchors)
			if len(anchors) != 0 {
				return nil, fmt.Errorf("dynamic formula cell missing from %s", file.Name)
			}
		}
		if err := writeExcelPart(writer, file.Name, content); err != nil {
			return nil, err
		}
	}
	if err := writeExcelPart(writer, "xl/metadata.xml", dynamicArrayMetadata); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return result.Bytes(), nil
}

func markExcelArrayCells(xml string, anchors map[string]bool) string {
	const start = `<c r="`
	var out strings.Builder
	for len(anchors) > 0 {
		index := strings.Index(xml, start)
		if index < 0 {
			break
		}
		end := index + len(start)
		next := strings.IndexByte(xml[end:], '"')
		if next < 0 {
			break
		}
		cell := xml[end : end+next]
		end += next + 1
		out.WriteString(xml[:end])
		if anchors[cell] {
			out.WriteString(` cm="1"`)
			delete(anchors, cell)
		}
		xml = xml[end:]
	}
	out.WriteString(xml)
	return out.String()
}

func readExcelPart(file *zip.File) (string, error) {
	reader, err := file.Open()
	if err != nil {
		return "", err
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	return string(data), err
}

func writeExcelPart(writer *zip.Writer, name, content string) error {
	part, err := writer.Create(name)
	if err != nil {
		return err
	}
	_, err = io.WriteString(part, content)
	return err
}
