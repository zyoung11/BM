package main

import "github.com/rivo/uniseg"

// displayWidth returns the number of terminal cells one string occupies in a
// non CJK locale where ambiguous width characters take a single cell,
// matching how terminals like foot render them. The runewidth package counts
// those characters as two cells which skews every padding calculation.
//
// displayWidth 返回一个字符串占用的终端单元格数。非 CJK 环境下歧义宽度字符
// 占一格，与 foot 等终端的渲染一致。runewidth 把这类字符算成两格，
// 使所有填充计算偏移。
func displayWidth(s string) int {
	return uniseg.StringWidth(s)
}
