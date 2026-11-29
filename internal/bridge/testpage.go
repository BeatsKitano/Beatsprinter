package bridge

import (
	"crypto/rand"
	_ "embed"
	"errors"
	"strings"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
)

// 一张 60×40 mm 的矢量 PDF，包含四种语言、三档字号和 20 mm 标尺。
// 此尺寸同时指定内容与本次驱动作业的纸型，换卷时队列旧默认值不影响本单。
//
//go:embed testpage.pdf
var testPagePDF []byte

// EnqueueTestPage 将用户的一次点击持久化为一份测试页。保留独立本地来源，
// 浏览器任务号即使重名也不会覆盖本机回执。队列消失等错误由正常打印流程记录。
func (s *Store) EnqueueTestPage(printer string) (Job, error) {
	if strings.TrimSpace(printer) == "" {
		return Job{}, errors.New("请选择打印机")
	}
	opt := printing.Options{
		Printer: printer, Copies: 1, Type: "application/pdf",
		Size: printing.Size{Width: 60, Height: 40},
	}
	return s.enqueue(desktopOrigin, rand.Text(), opt, testPagePDF)
}
