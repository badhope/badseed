package api

import (
	"bytes"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestParseRosterCSVQuotedMultilineAndTSV(t *testing.T) {
	csvData := []byte("\xef\xbb\xbf学号,姓名,备注\n001,\"张,三\",\"第一行\n第二行\"\n002,李四,\n001,\"张,三\",重复\n")
	got, err := parseRosterCSV(csvData)
	if err != nil {
		t.Fatalf("CSV 解析失败: %v", err)
	}
	if len(got) != 2 || got[0].StudentNo != "001" || got[0].Name != "张,三" || got[1].Name != "李四" {
		t.Fatalf("CSV 解析结果异常: %+v", got)
	}
	tsv := []byte("学号\t姓名\n20240001\t王五\n20240002\t赵六\n")
	got, err = parseRosterCSV(tsv)
	if err != nil || len(got) != 2 || got[0].StudentNo != "20240001" || got[1].Name != "赵六" {
		t.Fatalf("TSV 解析结果异常: %+v err=%v", got, err)
	}
	ws := []byte("学号 姓名\n20240003 钱七\n20240004 孙八\n")
	got, err = parseRosterCSV(ws)
	if err != nil || len(got) != 2 || got[0].Name != "钱七" || got[1].StudentNo != "20240004" {
		t.Fatalf("空白分列名单解析异常: %+v err=%v", got, err)
	}
}

func TestParseRosterXLSXWithExcelize(t *testing.T) {
	f := excelize.NewFile()
	sheet := f.GetSheetName(0)
	_ = f.SetCellValue(sheet, "A1", "学号")
	_ = f.SetCellValue(sheet, "B1", "姓名")
	_ = f.SetCellValue(sheet, "A2", "20240001")
	_ = f.SetCellValue(sheet, "B2", "张三")
	_ = f.SetCellValue(sheet, "A3", 20240002)
	_ = f.SetCellValue(sheet, "B3", "李四")
	// 第三行加一个带引号/空格的名字，确认 inline string / 普通字符串都能读取。
	_ = f.SetCellValue(sheet, "B4", "王 五")
	_ = f.SetCellValue(sheet, "A4", "20240003")
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatalf("生成测试 XLSX 失败: %v", err)
	}
	got, err := parseRosterXLSX(buf.Bytes())
	if err != nil {
		t.Fatalf("XLSX 解析失败: %v", err)
	}
	if len(got) != 3 || got[0].StudentNo != "20240001" || got[0].Name != "张三" || got[1].StudentNo != "20240002" || got[2].Name != "王 五" {
		t.Fatalf("XLSX 解析结果异常: %+v", got)
	}
	if _, err := parseRosterXLSX([]byte("not a zip")); err == nil {
		t.Fatal("损坏的 XLSX 应返回错误")
	}
	if _, err := parseRosterFile("名单.xlsx", buf.Bytes()); err != nil {
		t.Fatalf("parseRosterFile 分派 XLSX 失败: %v", err)
	}
}
