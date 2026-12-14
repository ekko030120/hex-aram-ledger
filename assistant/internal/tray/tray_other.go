//go:build !windows

package tray

type Callbacks struct {
	OnOpenUI    func()
	OnToggleHUD func()
	OnQuit      func()
}

type Tray struct{}

func Start(cb Callbacks) *Tray { return &Tray{} }
func (t *Tray) Close()         {}
