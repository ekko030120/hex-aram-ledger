package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"hex-aram-assistant/internal/damage"
	"hex-aram-assistant/internal/engine"
	"hex-aram-assistant/internal/ui"
)

// complianceForbiddenRegexes guards every user-facing surface of the Windows Desktop Assistant
// (embedded HTML/JS UI, HUD, release.json changelog, and generated match/leaderboard/clearance texts)
// against gambling, cash/red-packet/transfer, bookkeeping, or game-cheat trigger terms.
var complianceForbiddenRegexes = []*regexp.Regexp{
	regexp.MustCompile(`赌|涉赌|博彩|博弈|菠菜`),
	regexp.MustCompile(`下注|押注|压注|底注|注码|注额|挂注|加注|筹码|买马|外围|赔率|赔付|盘口|庄家|闲家|庄闲|坐庄|开盘|封盘|抽水|返水|返现|抽成`),
	regexp.MustCompile(`现金|资金|红包|发包|拆包|拼手气|手气王|挂包|合包|转账|收款|付款|支付|支付宝|提现|充值|佣金|赏金|罚款|罚金|彩头|彩金|奖金|盈亏|人民币|RMB|CNY|¥|￥`),
	regexp.MustCompile(`账本|记账|结账|清账|平账|算账|对账|账单|封账|总账|丢账|串账|入账|看账|混账|主盘|副盘|微信`),
	regexp.MustCompile(`外挂|作弊|破解|注入|内存|钩子|透视|自瞄|锁血|封号|防封|反作弊|抓包|改包|篡改`),
	regexp.MustCompile(`炸金花|扎金花|梭哈|斗牛|牛牛|神龙炸弹|豹子|扑克|麻将|棋牌`),
	regexp.MustCompile(`给[^，。\n]{0,6}组发|官方(?:本地|结算|只读)接口|只读官方接口`),
}

func assertNoSensitiveWords(t *testing.T, label, text string) {
	t.Helper()
	for _, rx := range complianceForbiddenRegexes {
		if loc := rx.FindStringIndex(text); loc != nil {
			matched := text[loc[0]:loc[1]]
			start := loc[0] - 24
			if start < 0 {
				start = 0
			}
			end := loc[1] + 24
			if end > len(text) {
				end = len(text)
			}
			t.Errorf("[COMPLIANCE] %s matched forbidden term %q near %q", label, matched, text[start:end])
		}
	}
}

func TestDesktopEmbeddedUIAndReleaseNotesZeroSensitiveWords(t *testing.T) {
	indexBytes, err := ui.Files.ReadFile("index.html")
	if err != nil {
		t.Fatalf("failed to read embedded index.html: %v", err)
	}
	hudBytes, err := ui.Files.ReadFile("hud.html")
	if err != nil {
		t.Fatalf("failed to read embedded hud.html: %v", err)
	}
	indexHTML := string(indexBytes)
	assertNoSensitiveWords(t, "ui/index.html", indexHTML)
	assertNoSensitiveWords(t, "ui/hud.html", string(hudBytes))

	relPath := filepath.Join("..", "..", "release.json")
	raw, err := os.ReadFile(relPath)
	if err != nil {
		t.Fatalf("failed to read assistant/release.json: %v", err)
	}
	assertNoSensitiveWords(t, "assistant/release.json", string(raw))

	// Also verify unit quick-switch buttons and layered disclaimer UI exist in the embedded desktop UI.
	for _, needle := range []string{
		"pickLedgerUnit('分')",
		"pickLedgerUnit('鸡')",
		"pickLedgerUnit('羊')",
		"pickLedgerUnit('牛')",
		`id="disclaimerModal"`,
		`id="sideDisclaimerSec"`,
		"Not endorsed by Riot Games.",
		"DISCLAIMER.md",
	} {
		if !strings.Contains(indexHTML, needle) {
			t.Errorf("expected desktop UI to include %s", needle)
		}
	}

	// Verify root DISCLAIMER.md contains zero sensitive words.
	discPath := filepath.Join("..", "..", "..", "DISCLAIMER.md")
	discRaw, err := os.ReadFile(discPath)
	if err != nil {
		t.Fatalf("failed to read DISCLAIMER.md: %v", err)
	}
	assertNoSensitiveWords(t, "DISCLAIMER.md", string(discRaw))

	// Scan every non-test Go source file under assistant/ (cmd, tray, hud, engine, damage, cloud, updater, etc.)
	// so no sensitive word can slip into tray tooltips, HUD strings, logs, or battle reports.
	assistantRoot := filepath.Join("..", "..")
	err = filepath.WalkDir(assistantRoot, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		b, readErr := os.ReadFile(p)
		if readErr != nil {
			return readErr
		}
		rel, _ := filepath.Rel(assistantRoot, p)
		assertNoSensitiveWords(t, filepath.ToSlash(rel), string(b))
		return nil
	})
	if err != nil {
		t.Fatalf("failed to walk assistant Go sources: %v", err)
	}
}

func TestDesktopDisclaimerAcceptancePersistsAcrossRestart(t *testing.T) {
	cfgDir := t.TempDir()
	e1 := engine.New(engine.Options{ConfigDir: cfgDir, DisableAutoUpdate: true})
	if got := e1.Snapshot().AcceptedDisclaimerVersion; got != "" {
		t.Fatalf("expected fresh config AcceptedDisclaimerVersion empty, got %q", got)
	}
	e1.AcceptDisclaimer("2026-04-v1")
	if got := e1.Snapshot().AcceptedDisclaimerVersion; got != "2026-04-v1" {
		t.Fatalf("expected AcceptedDisclaimerVersion=2026-04-v1, got %q", got)
	}
	// Reload fresh engine pointing to the same ConfigDir: acceptance must persist across restarts.
	e2 := engine.New(engine.Options{ConfigDir: cfgDir, DisableAutoUpdate: true})
	if got := e2.Snapshot().AcceptedDisclaimerVersion; got != "2026-04-v1" {
		t.Fatalf("expected persisted AcceptedDisclaimerVersion=2026-04-v1 after restart, got %q", got)
	}
}

func TestDesktopAllDemoReportsZeroSensitiveWords(t *testing.T) {
	for _, preset := range []string{"5p", "2+2", "solo", "10p", "remake"} {
		eng := damage.NewEngine(filepath.Join(t.TempDir(), preset+".json"))
		if err := eng.LoadDemoPreset(preset); err != nil {
			t.Fatalf("LoadDemoPreset(%s): %v", preset, err)
		}
		eng.OpenDemoVote()
		for _, soloMode := range []damage.SoloPayoutMode{
			damage.SoloPayoutGrab1,
			damage.SoloPayoutHeadTail,
			damage.SoloPayoutWinnerTakesAll,
			damage.SoloPayoutKeepMid,
		} {
			eng.SetLedgerRule(damage.LedgerRule{
				Unit:      "分",
				MainStake: 100,
				HookStake: 100,
				SoloMode:  soloMode,
				Solo3Mode: soloMode,
			})
			snap := eng.Snapshot()
			tag := preset + ":" + string(soloMode)
			assertNoSensitiveWords(t, tag+":modeFormula", snap.ModeFormula)
			assertNoSensitiveWords(t, tag+":leaderboardText", snap.Leaderboard.LeaderboardText)
			assertNoSensitiveWords(t, tag+":nightLedgerText", snap.NightLedger.Text)
			if snap.ActiveRound != nil {
				assertNoSensitiveWords(t, tag+":roundReport", snap.ActiveRound.ReportText)
				assertNoSensitiveWords(t, tag+":formulaSummary", snap.ActiveRound.FormulaSummary)
				assertNoSensitiveWords(t, tag+":ledgerNote", snap.ActiveRound.LedgerNote)
			}
			if snap.ActiveVote != nil {
				assertNoSensitiveWords(t, tag+":voteReason", snap.ActiveVote.Reason)
			}
		}
	}
}
