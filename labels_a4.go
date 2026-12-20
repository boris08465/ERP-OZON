package main

import (
	"bytes"
	"strings"

	"github.com/jung-kurt/gofpdf"
)

func renderA4Labels(units []labelUnit) ([]byte, error) {
	const cellWidth, cellHeight = 90.0, 60.0
	const pageLeft, pageTop = 15.0, 19.7
	pdf := gofpdf.New("P", "mm", "A4", "/usr/share/fonts/truetype/dejavu")
	deterministicLabelPDF(pdf)
	pdf.SetMargins(0, 0, 0)
	pdf.SetAutoPageBreak(false, 0)
	pdf.SetLineWidth(0.3)
	pdf.AddUTF8Font("DejaVu", "", "DejaVuSans.ttf")
	pdf.AddUTF8Font("Serif", "", "DejaVuSerif.ttf")
	if pdf.Err() {
		return nil, pdf.Error()
	}

	for index, unit := range units {
		position := index % 8
		if position == 0 {
			pdf.AddPage()
		}
		x := pageLeft + float64(position%2)*cellWidth
		y := pageTop + float64(position/2)*cellHeight
		pdf.Rect(x, y, cellWidth, cellHeight, "D")
		if err := drawProductLabel(pdf, unit, x, y); err != nil {
			return nil, err
		}
		if unit.Serial != "" {
			pdf.SetFont("DejaVu", "", 6)
			lines := pdf.SplitText("Серийный № "+unit.Serial, 43)
			if len(lines) > 2 {
				return nil, bad("Серийный номер не помещается на товарной этикетке A4")
			}
			for line, text := range lines {
				pdf.SetXY(x+43, y+53.3+float64(line)*2.65)
				pdf.CellFormat(43, 2.65, text, "", 0, "R", false, 0, "")
			}
		}
	}

	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func drawA4Code(pdf *gofpdf.Fpdf, code string, qrX, qrY, extent, textX, textY, width float64) error {
	if err := drawLabelQR(pdf, code, qrX, qrY, extent); err != nil {
		return err
	}
	pdf.SetFont("DejaVu", "", 6)
	line := "Код ERP: " + code
	if pdf.GetStringWidth(line) > width {
		pdf.SetFont("DejaVu", "", 5)
		if pdf.GetStringWidth(line) > width {
			return bad("Код экземпляра слишком длинный для товарной этикетки A4")
		}
	}
	pdf.SetXY(textX, textY)
	pdf.CellFormat(width, 2.25, line, "", 0, "C", false, 0, "")
	return pdf.Error()
}

func drawProductLabel(pdf *gofpdf.Fpdf, unit labelUnit, x, y float64) error {
	pdf.SetFont("Serif", "", 8)
	pdf.SetXY(x+4, y+2.6)
	pdf.CellFormat(45, 3.4, "Наименование:", "", 0, "L", false, 0, "")
	if !writeLabelText(pdf, unit.Name, x+4, y+6.6, 48, 4.1, 11, 3) {
		return bad("Наименование не помещается на товарной этикетке A4")
	}
	pdf.SetFont("Serif", "", 8)
	pdf.SetXY(x+4, y+19.5)
	pdf.CellFormat(45, 3.4, "Артикул: "+unit.SKU, "", 0, "L", false, 0, "")
	if err := drawA4Code(pdf, unit.Code, x+60.5, y+0.9, 19.2, x+51, y+20.4, 38); err != nil {
		return err
	}
	if unit.Description != "" && !writeLabelText(pdf, "Описание: "+unit.Description, x+4, y+23.4, 82, 2.8, 8, 10) {
		return bad("Описание не помещается на товарной этикетке A4")
	}
	pdf.SetFont("Serif", "", 7)
	pdf.SetXY(x+4, y+51.5)
	pdf.CellFormat(41, 3.2, unit.Tariff, "", 0, "L", false, 0, "")
	if unit.Test {
		pdf.SetXY(x+4, y+55.1)
		pdf.CellFormat(41, 3.2, "Тестовый экземпляр", "", 0, "L", false, 0, "")
	}
	drawShipmentCaption(pdf, unit, x+43, y+51.5, 43, "R")
	return pdf.Error()
}

func writeLabelText(pdf *gofpdf.Fpdf, text string, x, y, width, lineHeight float64, fontSize, maxLines int) bool {
	text = strings.Join(strings.Fields(text), " ")
	for size := fontSize; size >= 7; size-- {
		pdf.SetFont("Serif", "", float64(size))
		lines := pdf.SplitText(text, width-2)
		if len(lines) > maxLines {
			continue
		}
		for index, line := range lines {
			pdf.SetXY(x, y+float64(index)*lineHeight)
			pdf.CellFormat(width, lineHeight, line, "", 0, "L", false, 0, "")
		}
		return true
	}
	return false
}
