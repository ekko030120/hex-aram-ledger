#!/usr/bin/env python3
"""Unit & integration tests for companion/lcu_bridge.py."""

import http.server
import json
import tempfile
import threading
import unittest
from pathlib import Path

import lcu_bridge


class TestLcuCredentialDiscovery(unittest.TestCase):
    def test_parse_valid_and_invalid_lockfiles(self):
        creds = lcu_bridge.parse_lockfile_content(
            "LeagueClient:12345:54321:abc_DEF-99:https"
        )
        self.assertIsNotNone(creds)
        assert creds is not None
        self.assertEqual(creds.port, 54321)
        self.assertEqual(creds.password, "abc_DEF-99")
        self.assertEqual(creds.pid, 12345)
        self.assertEqual(creds.source, "lockfile")

        # 0-byte WeGame empty content & malformed content return None
        self.assertIsNone(lcu_bridge.parse_lockfile_content(""))
        self.assertIsNone(lcu_bridge.parse_lockfile_content("   \r\n  "))
        self.assertIsNone(lcu_bridge.parse_lockfile_content("incomplete:123"))
        self.assertIsNone(
            lcu_bridge.parse_lockfile_content("LeagueClient:1:99999:pw:https")
        )

    def test_parse_lcu_command_line_variants(self):
        cmd1 = (
            r'"D:\WeGameApps\英雄联盟\LeagueClient\LeagueClientUx.exe" '
            r"--remoting-auth-token=WeGame_Token-42 --app-port=61234 --app-pid=8888"
        )
        c1 = lcu_bridge.parse_lcu_command_line(cmd1)
        self.assertIsNotNone(c1)
        assert c1 is not None
        self.assertEqual(c1.port, 61234)
        self.assertEqual(c1.password, "WeGame_Token-42")
        self.assertEqual(c1.pid, 8888)
        self.assertEqual(c1.source, "process_cmdline")

        cmd_quoted = (
            'LeagueClientUx.exe "--app-port=50123" "--remoting-auth-token=Tok_77=="'
        )
        c2 = lcu_bridge.parse_lcu_command_line(cmd_quoted)
        self.assertIsNotNone(c2)
        assert c2 is not None
        self.assertEqual(c2.port, 50123)
        self.assertEqual(c2.password, "Tok_77==")

        # Multiline process list must keep port and token from the SAME process line
        multiline = (
            "LeagueClientUxRender.exe --app-port=11111\n"
            "LeagueClientUx.exe --app-port=54321 --remoting-auth-token=SameLineTok"
        )
        c3 = lcu_bridge.parse_lcu_command_line(multiline)
        self.assertIsNotNone(c3)
        assert c3 is not None
        self.assertEqual(c3.port, 54321)
        self.assertEqual(c3.password, "SameLineTok")

        self.assertIsNone(lcu_bridge.parse_lcu_command_line("notepad.exe"))

    def test_stale_lockfile_falls_back_to_process_cmdline_when_probe_rejects(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            stale_lock = Path(tmpdir) / "lockfile"
            stale_lock.write_text(
                "LeagueClient:999:59999:DeadToken:https", encoding="utf-8"
            )

            def fake_probe(creds: lcu_bridge.LcuCredentials) -> bool:
                return creds.port == 55222

            creds, diags = lcu_bridge.discover_lcu_credentials(
                explicit_lockfile=str(stale_lock),
                candidate_paths=[],
                cmdline_provider=lambda: "--app-port=55222 --remoting-auth-token=LiveTok==",
                probe_fn=fake_probe,
            )
            self.assertIsNotNone(creds)
            assert creds is not None
            self.assertEqual(creds.source, "process_cmdline")
            self.assertEqual(creds.port, 55222)
            self.assertEqual(creds.password, "LiveTok==")
            self.assertTrue(any("stale_lockfile" in d for d in diags))

    def test_decode_windows_output_handles_utf8_gbk_and_invalid_bytes(self):
        gbk_bytes = r'D:\WeGameApps\英雄联盟\LeagueClientUx.exe --app-port=50000'.encode("gbk")
        self.assertIn("英雄联盟", lcu_bridge._decode_windows_output(gbk_bytes))
        self.assertIn("--app-port=50000", lcu_bridge._decode_windows_output(b"\xff\xfe--app-port=50000"))

    def test_dual_channel_fallback_when_wegame_lockfile_is_0_bytes(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            zero_lock = Path(tmpdir) / "lockfile"
            zero_lock.write_bytes(b"")  # Chinese WeGame 0-byte lockfile!

            called = {"count": 0}

            def fake_cmdline() -> str:
                called["count"] += 1
                return "--app-port=55111 --remoting-auth-token=FallbackToken99"

            creds, diags = lcu_bridge.discover_lcu_credentials(
                explicit_lockfile=str(zero_lock),
                candidate_paths=[],
                cmdline_provider=fake_cmdline,
            )
            self.assertEqual(called["count"], 1)
            self.assertIsNotNone(creds)
            assert creds is not None
            self.assertEqual(creds.source, "process_cmdline")
            self.assertEqual(creds.port, 55111)
            self.assertEqual(creds.password, "FallbackToken99")
            self.assertTrue(any("empty_0_bytes" in d for d in diags))

    def test_valid_lockfile_wins_without_invoking_process_cmdline(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            good_lock = Path(tmpdir) / "lockfile"
            good_lock.write_text(
                "LeagueClient:4321:58888:LockToken123:https", encoding="utf-8"
            )

            called = {"count": 0}

            def should_not_be_called() -> str:
                called["count"] += 1
                return "--app-port=11111 --remoting-auth-token=Wrong"

            creds, _ = lcu_bridge.discover_lcu_credentials(
                explicit_lockfile=str(good_lock),
                candidate_paths=[],
                cmdline_provider=should_not_be_called,
            )
            self.assertEqual(called["count"], 0)
            self.assertIsNotNone(creds)
            assert creds is not None
            self.assertEqual(creds.source, "lockfile")
            self.assertEqual(creds.port, 58888)
            self.assertEqual(creds.password, "LockToken123")


class TestLcuMatchNormalization(unittest.TestCase):
    def test_normalize_match_detail_filters_local_team_and_detects_banned_augments(self):
        game = {
            "gameId": 777888999,
            "gameMode": "ARAM",
            "mapId": 12,
            "queueId": 2400,
            "gameType": "MATCHED_GAME",
            "gameDuration": 1140,
            "participantIdentities": [
                {"participantId": 1, "player": {"puuid": "p-local", "gameName": "炫神", "tagLine": "8888"}},
                {"participantId": 2, "player": {"puuid": "p-2", "gameName": "老陈"}},
                {"participantId": 6, "player": {"puuid": "p-enemy", "gameName": "敌方路人"}},
            ],
            "participants": [
                {
                    "participantId": 1,
                    "teamId": 100,
                    "championId": 126,
                    "stats": {
                        "win": True,
                        "totalDamageDealtToChampions": 56789,
                        "totalDamageTaken": 22000,
                        "goldEarned": 15900,
                        "kills": 15,
                        "deaths": 5,
                        "assists": 20,
                        "totalHeal": 1500,
                        "pentaKills": 1,
                        "playerAugment1": 1001,
                    },
                },
                {
                    "participantId": 2,
                    "teamId": 100,
                    "championId": 54,
                    "stats": {
                        "win": True,
                        "totalDamageDealtToChampions": 42000,
                        "totalDamageTaken": 48000,
                        "goldEarned": 14200,
                        "kills": 9,
                        "deaths": 11,
                        "assists": 18,
                        "totalHeal": 800,
                        "pentaKills": 0,
                        "playerAugment1": 1025,  # 俯冲轰炸
                        "playerAugment2": 2032,  # 鲨鱼诱饵
                    },
                },
                {
                    "participantId": 6,
                    "teamId": 200,
                    "championId": 81,
                    "stats": {
                        "win": False,
                        "totalDamageDealtToChampions": 30000,
                        "totalDamageTaken": 25000,
                        "goldEarned": 13000,
                        "kills": 6,
                        "deaths": 10,
                        "assists": 12,
                        "totalHeal": 0,
                        "pentaKills": 0,
                    },
                },
            ],
        }

        self.assertTrue(lcu_bridge.is_aram_or_hextech_game(game))
        norm = lcu_bridge.normalize_match_detail(game, local_puuid="p-local")
        self.assertEqual(norm["gameId"], "777888999")
        self.assertEqual(norm["matchOutcome"], "win")
        self.assertEqual(norm["queueName"], "海克斯大乱斗")
        # Only local team (teamId 100) included
        self.assertEqual(len(norm["players"]), 2)
        self.assertEqual(norm["players"][0]["summonerName"], "炫神#8888")
        self.assertEqual(norm["players"][0]["pentakills"], 1)
        self.assertEqual(len(norm["bannedAugmentsDetected"]), 2)
        self.assertEqual(
            {b["augmentId"] for b in norm["bannedAugmentsDetected"]}, {1025, 2032}
        )

        # With include_all_teams=True (10p custom), includes both sides
        norm_all = lcu_bridge.normalize_match_detail(
            game, local_puuid="p-local", include_all_teams=True
        )
        self.assertEqual(len(norm_all["players"]), 3)
        self.assertEqual(norm_all["players"][2]["team10p"], "red")

    def test_normalize_eog_stats_block_upper_snake_case_keys(self):
        eog = {
            "gameId": 555666,
            "gameType": "MATCHED_GAME",
            "gameLength": 980,
            "localPlayer": {"teamId": 200},
            "teams": [
                {
                    "teamId": 100,
                    "isWinningTeam": True,
                    "players": [{"summonerName": "对面A", "stats": {}}],
                },
                {
                    "teamId": 200,
                    "isWinningTeam": False,
                    "players": [
                        {
                            "riotIdGameName": "龙神",
                            "stats": {
                                "TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 49315,
                                "TOTAL_DAMAGE_TAKEN": 31000,
                                "GOLD_EARNED": 14900,
                                "CHAMPIONS_KILLED": 11,
                                "NUM_DEATHS": 9,
                                "ASSISTS": 22,
                                "TOTAL_HEAL": 1200,
                                "PENTA_KILLS": 0,
                                "PLAYER_AUGMENT_1": 1310,  # 小丑学院
                            },
                        }
                    ],
                },
            ],
        }
        norm = lcu_bridge.normalize_eog_stats_block(eog)
        self.assertEqual(norm["matchOutcome"], "loss")
        self.assertEqual(len(norm["players"]), 1)
        self.assertEqual(norm["players"][0]["summonerName"], "龙神")
        self.assertEqual(norm["players"][0]["damage"], 49315)
        self.assertEqual(norm["players"][0]["kills"], 11)
        self.assertEqual(norm["bannedAugmentsDetected"][0]["augmentId"], 1310)
        self.assertEqual(norm["bannedAugmentsDetected"][0]["cnName"], "小丑学院")

        # Defeat detection via localPlayer.stats.LOSE & Hextech KIWI mode naming
        eog_kiwi_lose = {
            "gameId": 555667,
            "gameType": "MATCHED_GAME",
            "gameMode": "KIWI",
            "localPlayer": {"teamId": 100, "stats": {"LOSE": 1}},
            "teams": [
                {
                    "teamId": 100,
                    "players": [
                        {
                            "summonerName": "阿伟",
                            "stats": {"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 28000},
                        }
                    ],
                }
            ],
        }
        norm_kiwi = lcu_bridge.normalize_eog_stats_block(eog_kiwi_lose)
        self.assertEqual(norm_kiwi["matchOutcome"], "loss")
        self.assertEqual(norm_kiwi["queueName"], "海克斯大乱斗")

    def test_watch_mode_excludes_previous_matches_during_waiting_for_stats(self):
        import urllib.error

        class FakeLcuClient:
            def get_json(self, endpoint: str):
                if endpoint == "/lol-summoner/v1/current-summoner":
                    return {"puuid": "p-local", "summonerId": 1}
                if endpoint == "/lol-end-of-game/v1/eog-stats-block":
                    raise urllib.error.HTTPError(
                        endpoint, 404, "Not Found", {}, None  # type: ignore[arg-type]
                    )
                if endpoint.startswith("/lol-match-history/v1/products/lol/current-summoner/matches"):
                    return {
                        "games": {
                            "games": [
                                {"gameId": 111000, "gameMode": "ARAM", "mapId": 12}
                            ]
                        }
                    }
                if endpoint == "/lol-match-history/v1/games/111000":
                    return {
                        "gameId": 111000,
                        "gameMode": "ARAM",
                        "mapId": 12,
                        "participants": [
                            {"participantId": 1, "teamId": 100, "stats": {"win": True}}
                        ],
                    }
                return None

        fake = FakeLcuClient()
        seen = lcu_bridge.seed_seen_game_ids(fake)
        self.assertEqual(seen, {"111000"})

        # During WaitingForStats, yesterday's game 111000 MUST NOT be returned!
        res = lcu_bridge.fetch_latest_lcu_match(
            fake, exclude_game_ids=seen, expected_game_id="222000"
        )
        self.assertIsNone(res)

        # Transient 404 is NOT fatal, whereas 401 and URLError ARE fatal
        err_404 = urllib.error.HTTPError("https://127.0.0.1", 404, "Not Found", {}, None)  # type: ignore[arg-type]
        err_401 = urllib.error.HTTPError("https://127.0.0.1", 401, "Unauthorized", {}, None)  # type: ignore[arg-type]
        err_conn = urllib.error.URLError("Connection refused")
        self.assertFalse(lcu_bridge.is_fatal_lcu_connection_error(err_404))
        self.assertTrue(lcu_bridge.is_fatal_lcu_connection_error(err_401))
        self.assertTrue(lcu_bridge.is_fatal_lcu_connection_error(err_conn))


class TestHttpPushIntegration(unittest.TestCase):
    def test_normalize_server_url_variants(self):
        self.assertEqual(
            lcu_bridge.normalize_server_url("aram.example.com"),
            "https://aram.example.com",
        )
        self.assertEqual(
            lcu_bridge.normalize_server_url("https://aram.example.com/?join=AB34CD"),
            "https://aram.example.com",
        )
        self.assertEqual(
            lcu_bridge.normalize_server_url("127.0.0.1:8787/"),
            "http://127.0.0.1:8787",
        )
        self.assertEqual(
            lcu_bridge.normalize_server_url("http://localhost:8787/api/health"),
            "http://localhost:8787",
        )

    def test_push_match_to_sync_server_with_pin_header(self):
        received = {}

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_POST(self):
                length = int(self.headers.get("Content-Length", "0"))
                received["path"] = self.path
                received["pin"] = self.headers.get("X-Room-Pin")
                received["user_agent"] = self.headers.get("User-Agent")
                received["body"] = json.loads(self.rfile.read(length).decode("utf-8"))
                resp = json.dumps({"ok": True, "duplicate": False}).encode("utf-8")
                self.send_response(201)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(resp)))
                self.end_headers()
                self.wfile.write(resp)

            def log_message(self, format, *args):
                pass

        server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
        port = server.server_address[1]
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            import os
            old_http = os.environ.get("HTTP_PROXY")
            old_https = os.environ.get("HTTPS_PROXY")
            os.environ["HTTP_PROXY"] = "http://127.0.0.1:1"
            os.environ["HTTPS_PROXY"] = "http://127.0.0.1:1"
            try:
                payload = lcu_bridge.build_demo_match_payload()
                res = lcu_bridge.push_match_to_sync_server(
                    server_url=f"http://127.0.0.1:{port}",
                    room_code="ab34cd",
                    payload=payload,
                    pin="2468",
                )
            finally:
                if old_http is None:
                    os.environ.pop("HTTP_PROXY", None)
                else:
                    os.environ["HTTP_PROXY"] = old_http
                if old_https is None:
                    os.environ.pop("HTTPS_PROXY", None)
                else:
                    os.environ["HTTPS_PROXY"] = old_https
            self.assertFalse(res.get("duplicate"))
            self.assertEqual(received["path"], "/api/rooms/AB34CD/ingest")
            self.assertEqual(received["pin"], "2468")
            self.assertIn("HexAramLedger-LCU-Companion", received["user_agent"] or "")
            self.assertEqual(len(received["body"]["players"]), 5)
        finally:
            server.shutdown()
            server.server_close()


class TestOnlyAramModesCount(unittest.TestCase):
    """Same queue-table rows as the desktop assistant's Go tests."""

    def test_queue_table_rows(self) -> None:
        cases = [
            ({"queueId": 450, "mapId": 12, "gameMode": "ARAM"}, True, False),
            ({"queueId": 2400, "mapId": 12, "gameMode": "KIWI"}, True, True),
            ({"queueId": 2410, "mapId": 12, "gameMode": "KIWI"}, True, True),
            ({"queueId": 2450, "mapId": 12, "gameMode": "KIWI_JADE"}, True, True),
            ({"queueId": 3200, "mapId": 12, "gameMode": "ARAM", "gameType": "CUSTOM_GAME"}, True, False),
            ({"queueId": 452, "mapId": 12, "gameMode": "ARAM"}, False, False),
            ({"queueId": 860, "mapId": 12, "gameMode": "ARAM"}, False, False),
            ({"gameMode": "ARAM", "queueType": "ARAM_BOT"}, False, False),
            ({"queueId": 920, "mapId": 12, "gameMode": "KINGPORO"}, False, False),
            ({"queueId": 420, "mapId": 11, "gameMode": "CLASSIC"}, False, False),
            ({"queueId": 0, "mapId": 11, "gameMode": "CLASSIC", "gameType": "CUSTOM_GAME"}, False, False),
            ({"queueId": 1700, "mapId": 30, "gameMode": "CHERRY"}, False, False),
            ({"queueId": 900, "mapId": 11, "gameMode": "URF"}, False, False),
        ]
        for game, counted, hextech in cases:
            verdict = lcu_bridge.classify_game(game)
            self.assertEqual(verdict["counted"], counted, game)
            self.assertEqual(verdict["hextech"], hextech, game)
            self.assertEqual(lcu_bridge.is_aram_or_hextech_game(game), counted, game)


class TestLcuCompanionHardening(unittest.TestCase):
    def test_queue_1700_cherry_excluded_and_2450_included_and_remake(self):
        self.assertFalse(
            lcu_bridge.is_aram_or_hextech_game(
                {"queueId": 1700, "gameMode": "CHERRY", "mapId": 30}
            )
        )
        self.assertTrue(
            lcu_bridge.is_aram_or_hextech_game({"queueId": 2450, "gameMode": "KIWI"})
        )
        self.assertTrue(
            lcu_bridge.is_remake(
                {"teams": [{"teamId": 100, "players": [{"gameEndedInIGNBSurrender": True}]}]}
            )
        )

    def test_gameclient_eog_direct_game_fetch_and_ux_log_discovery(self):
        import urllib.error

        class DirectFetchClient:
            def get_json(self, endpoint: str):
                if endpoint == "/lol-summoner/v1/current-summoner":
                    return {"puuid": "p-1", "summonerId": 1}
                if endpoint in (
                    "/lol-end-of-game/v1/eog-stats-block",
                    "/lol-end-of-game/v1/gameclient-eog-stats-block",
                ):
                    raise urllib.error.HTTPError(endpoint, 404, "Not Found", {}, None)  # type: ignore[arg-type]
                if endpoint == "/lol-match-history/v1/games/20260414":
                    return {
                        "gameId": 20260414,
                        "queueId": 2450,
                        "gameMode": "KIWI",
                        "gameDuration": 900,
                        "participants": [
                            {
                                "participantId": 1,
                                "teamId": 100,
                                "puuid": "p-1",
                                "riotIdGameName": "测试玩家",
                                "stats": {
                                    "win": True,
                                    "totalDamageDealtToChampions": 48000,
                                    "playerAugment1": 1025,
                                },
                            }
                        ],
                    }
                raise AssertionError(f"unexpected fallback endpoint: {endpoint}")

        match = lcu_bridge.fetch_latest_lcu_match(
            DirectFetchClient(), expected_game_id="20260414"
        )
        self.assertIsNotNone(match)
        assert match is not None
        self.assertEqual(match["gameId"], "20260414")
        self.assertEqual(match["queueName"], "海克斯大乱斗")
        self.assertEqual(match["bannedAugmentsDetected"][0]["augmentId"], 1025)

        # Ux log fallback discovery (PID preference, -tracing exclusion, 64KB cap)
        with tempfile.TemporaryDirectory() as tmpdir:
            p = Path(tmpdir)
            (p / "2026-04-14T22-00-00_5555_LeagueClientUx-tracing.log").write_text(
                "https://riot:TracingBad@127.0.0.1:11111", encoding="utf-8"
            )
            (p / "2026-04-14T21-55-00_5555_LeagueClientUx.log").write_text(
                "https://riot:UxLogGood==@127.0.0.1:53456\n" + ("x" * 70000),
                encoding="utf-8",
            )
            creds, diags = lcu_bridge.discover_lcu_credentials(
                candidate_paths=[],
                cmdline_provider=lambda: "",
                log_dirs=[tmpdir],
                active_pids=[5555],
            )
            self.assertIsNotNone(creds)
            assert creds is not None
            self.assertEqual(creds.source, "ux_log")
            self.assertEqual(creds.port, 53456)
            self.assertEqual(creds.password, "UxLogGood==")
            self.assertTrue(any("ux_log_hit" in d for d in diags))

            # Ux log with Riot Client URL BEFORE LCU --app-port/--remoting-auth-token -> MUST prefer LCU port!
            (p / "2026-04-14T22-10-00_6666_LeagueClientUx.log").write_text(
                "https://riot:RiotClientTok@127.0.0.1:41111/\n"
                "--riotclient-app-port=41111 --app-port=54444 --remoting-auth-token=LcuRealTok== --app-pid=6666\n",
                encoding="utf-8",
            )
            creds2, _ = lcu_bridge.discover_lcu_credentials(
                candidate_paths=[],
                cmdline_provider=lambda: "",
                log_dirs=[tmpdir],
                active_pids=[6666],
                probe_fn=lambda c: c.port in (41111, 54444),
            )
            self.assertIsNotNone(creds2)
            assert creds2 is not None
            self.assertEqual(creds2.port, 54444)
            self.assertEqual(creds2.password, "LcuRealTok==")

            # gameclient-eog-stats-block with both teams & local_puuid on red team winning
            gc_red = {
                "gameId": 999888777,
                "statsBlock": {
                    "queueId": 2400,
                    "gameMode": "KIWI",
                    "players": [
                        {"puuid": "p-blue", "teamId": 100, "riotIdGameName": "蓝一", "stats": {"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 30000, "LOSE": 1}},
                        {"puuid": "p-red-me", "teamId": 200, "riotIdGameName": "红本尊", "augmentPlatformIds": [1310], "stats": {"TOTAL_DAMAGE_DEALT_TO_CHAMPIONS": 51000, "WIN": 1}},
                    ],
                },
            }
            norm = lcu_bridge.normalize_eog_stats_block(gc_red, include_all_teams=False, local_puuid="p-red-me")
            self.assertEqual(norm["matchOutcome"], "win")
            self.assertEqual(len(norm["players"]), 1)
            self.assertEqual(norm["players"][0]["summonerName"], "红本尊")
            self.assertEqual(norm["bannedAugmentsDetected"][0]["augmentId"], 1310)

    def test_read_lockfile_handles_windows_delete_on_close_sharing(self):
        import os

        if os.name != "nt":
            return
        import ctypes
        from ctypes import wintypes

        kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
        CreateFileW = kernel32.CreateFileW
        CreateFileW.argtypes = [
            wintypes.LPCWSTR,
            wintypes.DWORD,
            wintypes.DWORD,
            wintypes.LPVOID,
            wintypes.DWORD,
            wintypes.DWORD,
            wintypes.HANDLE,
        ]
        CreateFileW.restype = wintypes.HANDLE
        WriteFile = kernel32.WriteFile
        WriteFile.argtypes = [
            wintypes.HANDLE,
            wintypes.LPCVOID,
            wintypes.DWORD,
            ctypes.POINTER(wintypes.DWORD),
            wintypes.LPVOID,
        ]
        WriteFile.restype = wintypes.BOOL
        CloseHandle = kernel32.CloseHandle
        CloseHandle.argtypes = [wintypes.HANDLE]
        CloseHandle.restype = wintypes.BOOL

        with tempfile.TemporaryDirectory() as tmpdir:
            lock_path = Path(tmpdir) / "lockfile"
            handle = CreateFileW(
                str(lock_path),
                0x80000000 | 0x40000000 | 0x00010000,  # GENERIC_READ | GENERIC_WRITE | DELETE
                0x00000001 | 0x00000002 | 0x00000004,  # SHARE READ | WRITE | DELETE
                None,
                2,  # CREATE_ALWAYS
                0x04000000,  # FILE_FLAG_DELETE_ON_CLOSE
                None,
            )
            self.assertNotEqual(handle, wintypes.HANDLE(-1).value)
            try:
                payload = b"LeagueClient:7777:56789:PyShareTok:https"
                written = wintypes.DWORD(0)
                self.assertTrue(WriteFile(handle, payload, len(payload), ctypes.byref(written), None))
                creds, reason = lcu_bridge.read_lockfile(lock_path)
                self.assertIsNotNone(creds, f"expected shared lockfile read to succeed, got {reason}")
                assert creds is not None
                self.assertEqual(creds.port, 56789)
                self.assertEqual(creds.password, "PyShareTok")
            finally:
                CloseHandle(handle)

    def test_tencent_dual_pid_ux_log_and_v16_kiwi_queues(self) -> None:
        self.assertEqual(
            lcu_bridge.extract_pids_from_ux_log_name(
                "2026-12-15T11-54-43_446708_432056_LeagueClientUx.log"
            ),
            [432056, 446708],
        )
        self.assertTrue(lcu_bridge.is_aram_or_hextech_game({"queueId": 3270, "gameMode": "KIWI", "mapId": 12}))
        self.assertTrue(lcu_bridge.is_aram_or_hextech_game({"queueId": 2410, "gameMode": "KIWI", "mapId": 12}))
        with tempfile.TemporaryDirectory() as tmpdir:
            lc_dir = Path(tmpdir) / "LeagueClient"
            lc_dir.mkdir(parents=True, exist_ok=True)
            log_path = lc_dir / "2026-12-15T11-54-43_446708_432056_LeagueClientUx.log"
            log_path.write_text(
                "Command line arguments: --riotclient-app-port=64402 --remoting-auth-token=CNRootTok --app-port=62673 --app-pid=446708\n",
                encoding="utf-8",
            )
            creds, diags = lcu_bridge.discover_ux_log_credentials(
                [lc_dir],
                active_pids=[446708],
                probe_fn=lambda c: c.port == 62673 and c.password == "CNRootTok",
            )
            self.assertIsNotNone(creds, f"expected CN root ux_log hit, diags={diags}")
            assert creds is not None
            self.assertEqual(creds.port, 62673)
            self.assertEqual(creds.password, "CNRootTok")

    def test_extract_install_dir_from_reg_value_with_cli_flags(self) -> None:
        self.assertEqual(
            lcu_bridge.extract_install_dir_from_reg_value(r'"G:\Games\LOL\uninst.exe" /S'),
            r"G:\Games\LOL",
        )
        self.assertEqual(
            lcu_bridge.extract_install_dir_from_reg_value(r"D:\wegame\英雄联盟(26)\TCLS\Client.exe --silent"),
            r"D:\wegame\英雄联盟(26)\TCLS",
        )
        self.assertEqual(
            lcu_bridge.extract_install_dir_from_reg_value(r'"D:\wegame\英雄联盟(26)"'),
            r"D:\wegame\英雄联盟(26)",
        )

    def test_normalize_match_detail_sorts_by_participant_id_ascending(self) -> None:
        game = {
            "gameId": 778899,
            "queueId": 2400,
            "gameMode": "KIWI",
            "mapId": 12,
            "gameDuration": 900,
            "participantIdentities": [
                {"participantId": i, "player": {"puuid": f"p{i}", "summonerId": 100 + i, "gameName": f"玩家{i}"}}
                for i in range(1, 6)
            ],
            # Deliberately shuffled participant order
            "participants": [
                {"participantId": 4, "teamId": 100, "championId": 99, "stats": {"win": True, "totalDamageDealtToChampions": 14000}},
                {"participantId": 2, "teamId": 100, "championId": 145, "stats": {"win": True, "totalDamageDealtToChampions": 12000}},
                {"participantId": 5, "teamId": 100, "championId": 126, "stats": {"win": True, "totalDamageDealtToChampions": 15000}},
                {"participantId": 1, "teamId": 100, "championId": 103, "stats": {"win": True, "totalDamageDealtToChampions": 11000}},
                {"participantId": 3, "teamId": 100, "championId": 222, "stats": {"win": True, "totalDamageDealtToChampions": 13000}},
            ],
        }
        orig_order = [p["participantId"] for p in game["participants"]]
        norm = lcu_bridge.normalize_match_detail(game, local_puuid="p1")
        self.assertEqual(
            [p["summonerName"] for p in norm["players"]],
            ["玩家1", "玩家2", "玩家3", "玩家4", "玩家5"],
        )
        # Input payload must not be mutated in place
        self.assertEqual([p["participantId"] for p in game["participants"]], orig_order)

    def test_watch_loop_resets_seeded_baseline_on_lcu_disconnect(self) -> None:
        from unittest import mock

        creds = lcu_bridge.LcuCredentials(
            port=29999,
            password="tok",
            pid=1234,
            source="test",
        )
        seed_calls = 0
        phase_calls = 0

        class FakeLcuClient:
            def __init__(self, _creds: lcu_bridge.LcuCredentials) -> None:
                pass

            def get_json(self, path: str):
                nonlocal phase_calls
                if path == "/lol-gameflow/v1/gameflow-phase":
                    phase_calls += 1
                    if phase_calls == 1:
                        raise ConnectionRefusedError("LCU restarted")
                    raise KeyboardInterrupt("stop watch test")
                return {}

        def fake_seed(_client) -> set[str]:
            nonlocal seed_calls
            seed_calls += 1
            return {f"baseline_{seed_calls}"}

        with (
            mock.patch.object(lcu_bridge, "discover_lcu_credentials", return_value=(creds, [])),
            mock.patch.object(lcu_bridge, "query_windows_league_pids", return_value=[]),
            mock.patch.object(lcu_bridge, "LcuHttpClient", FakeLcuClient),
            mock.patch.object(lcu_bridge, "seed_seen_game_ids", side_effect=fake_seed),
            mock.patch.object(lcu_bridge.time, "sleep", return_value=None),
        ):
            with self.assertRaises(KeyboardInterrupt):
                lcu_bridge.main(["--room", "ABC123", "--interval", "0.01"])

        self.assertEqual(
            seed_calls,
            2,
            "expected seed_seen_game_ids to re-run after LCU fatal disconnect/reconnect",
        )


if __name__ == "__main__":
    unittest.main()
