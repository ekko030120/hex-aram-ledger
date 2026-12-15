//go:build !windows

package tray

type Callbacks struct {
	OnOpenUI       func()
	OnBalloonClick func()
	OnToggleHUD    func()
	OnCheckUpdate  func()
	OnQuit         func()
}

type Tray struct{}

func Start(cb Callbacks) *Tray                { return &Tray{} }
func (t *Tray) ShowBalloon(title, msg string) {}
func (t *Tray) Close()                        {}
