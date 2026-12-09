//go:build !windows

package platform

import (
	"context"
	"fmt"
)

func Paste(text, mode string) (string, string) {
	return "failed", "仅 Windows 支持剪贴板与粘贴"
}
func Open(url string)                                    { fmt.Println("Open the local connection page in your browser.") }
func Alert(text string)                                  { fmt.Println(text) }
func Tray(ctx context.Context, open, pause, quit func()) { <-ctx.Done() }
func DesktopCheck(path string) bool                      { return false }
func CheckTarget(path string)                            {}
func RestrictTarget(pid uint32)                          {}
