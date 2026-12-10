package pod

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

func TestFailLine(t *testing.T) {
	lines := func(ls ...string) string { return strings.Join(ls, "\n") + "\n" }
	cases := []struct {
		name, screen, want string
	}{
		{"a vLLM progress bar after a traceback gives the exception", lines(
			"Traceback (most recent call last):",
			`  File "run.py", line 12, in <module>`,
			`    raise ValueError("bad shape")`,
			"ValueError: bad shape (3, 4)",
			"Processed prompts:  45%|████▌     | 9/20 [00:31<00:38,  3.50s/it]",
		), "ValueError: bad shape (3, 4)"},
		{"tqdm only gives the fallback", lines(
			"Processed prompts:  45%|████▌     | 9/20 [00:31<00:38,  3.50s/it]",
			" 80%|████████  | 8/10 [00:02<00:00,  3.9it/s]",
		), "80%|████████  | 8/10 [00:02<00:00,  3.9it/s]"},
		{"MPClient: complete after an engine error gives the error", lines(
			"INFO 12-06 10:00:01 loading weights",
			"RuntimeError: Engine core initialization failed. See root cause above.",
			"MPClient: complete",
		), "RuntimeError: Engine core initialization failed. See root cause above."},
		{"between turns after Killed gives Killed", lines(
			"● Training the probe",
			"bash: line 1:  4242 Killed                  python train.py",
			"result: error_during_execution · 4 turns · $0.1200",
			BetweenTurns,
		), "bash: line 1:  4242 Killed                  python train.py"},
		{"ANSI colour is stripped", lines(
			"\x1b[32mINFO\x1b[0m starting",
			"\x1b[1;31mModuleNotFoundError\x1b[0m: No module named 'vllm'",
			"\x1b[2mMPClient: complete\x1b[0m",
		), "ModuleNotFoundError: No module named 'vllm'"},
		{"a plain last line with no error is that line", lines(
			"● Reading the data",
			"wrote 40 rows to out.csv",
			"",
		), "wrote 40 rows to out.csv"},
		{"noise after a plain line gives the plain line", lines(
			"wrote 40 rows to out.csv",
			"⠋ Loading",
			"\rstep 1\rstep 2",
			"❯",
			"╭──────╮",
			"Pane is dead (status 1, Sat Dec  6 10:00:00 2026)",
		), "wrote 40 rows to out.csv"},
		{"a Go panic", lines("panic: runtime error: index out of range [3]", "", "goroutine 1 [running]:", "main.main()"), "panic: runtime error: index out of range [3]"},
		{"CUDA out of memory", lines("torch.OutOfMemoryError: CUDA out of memory. Tried to allocate 2.00 GiB", "MPClient: complete"), "torch.OutOfMemoryError: CUDA out of memory. Tried to allocate 2.00 GiB"},
		{"a Node error", lines("Error: Cannot find module 'left-pad'", "    at Module._resolveFilename (node:internal)", "Node.js v22.1.0"), "Error: Cannot find module 'left-pad'"},
		{"only the between-turns marker falls back to it", lines(BetweenTurns), BetweenTurns},
		// The end of a vLLM log a campaign unit kept: the engine's traceback
		// at ERROR level, then the parent's own, plain.
		{"a vLLM engine traceback", lines(
			"(EngineCore pid=2611) ERROR 12-04 00:06:30 [core.py:1757] EngineCore failed to start.",
			"(EngineCore pid=2611) ERROR 12-04 00:06:30 [core.py:1757] Traceback (most recent call last):",
			"(EngineCore pid=2611) ERROR 12-04 00:06:30 [core.py:1757]     raise ValueError(",
			"(EngineCore pid=2611) ERROR 12-04 00:06:30 [core.py:1757] ValueError: No available memory for the cache blocks.",
			"Process EngineCore:",
			"Traceback (most recent call last):",
			`  File "/usr/local/lib/python3.11/dist-packages/vllm/v1/core/kv_cache_planning.py", line 107, in _check_enough_kv_cache_memory`,
			"    raise ValueError(",
			"ValueError: No available memory for the cache blocks.",
		), "ValueError: No available memory for the cache blocks."},
		{"the engine's error under its shutdown lines keeps its prefix", lines(
			"(EngineCore pid=2611) ERROR 12-04 00:06:30 [core.py:1757]     raise ValueError(",
			"(EngineCore pid=2611) ERROR 12-04 00:06:30 [core.py:1757] ValueError: No available memory for the cache blocks.",
			"(EngineCore pid=2611) INFO 12-04 00:06:31 [core.py:1746] [shutdown] EngineCore: exiting busy loop",
			"(MainProcess pid=2590) INFO 12-04 00:06:31 [core_client.py:829] [shutdown] MPClient: complete",
		), "(EngineCore pid=2611) ERROR 12-04 00:06:30 [core.py:1757] ValueError: No available memory for the cache blocks."},
		// The next cases are constructed: the shapes are the ones the audit
		// named, and no campaign of the user's kept such a screen.
		{"an exception behind a process tag, a plain line after it", lines(
			"(EngineCore pid=33160) ValueError: No available memory for the cache blocks.",
			"wrote 12 of 40 rows to out.jsonl",
		), "(EngineCore pid=33160) ValueError: No available memory for the cache blocks."},
		{"a failed pytest run gives the E line, not the count", lines(
			"    import fit_kit",
			"E   ModuleNotFoundError: No module named 'fit_kit'",
			"=========================== short test summary info ===========================",
			"FAILED tests/test_fit.py::test_fit - ModuleNotFoundError: No module named 'fit_kit'",
			"============================== 1 failed in 0.12s ===============================",
		), "E   ModuleNotFoundError: No module named 'fit_kit'"},
		// A server's own shutdown lines, as a campaign recorded them.
		{"only log chatter gives its last line", lines(
			"(EngineCore pid=33160) INFO 12-04 05:54:00 [core.py:1698] [shutdown] EngineCore: trigger received signal=SIGTERM",
			"(EngineCore pid=33160) INFO 12-04 05:54:00 [core.py:1746] [shutdown] EngineCore: exiting busy loop",
		), "(EngineCore pid=33160) INFO 12-04 05:54:00 [core.py:1746] [shutdown] EngineCore: exiting busy loop"},
		// Constructed, for the rule on a log's chatter.
		{"a script that logs all it says keeps its last line, over a bar", lines(
			"INFO:root:loaded 40 rows",
			"INFO:root:validation failed: 3 rows had NaN",
			" 80%|████████  | 8/10 [00:02<00:00,  3.9it/s]",
		), "INFO:root:validation failed: 3 rows had NaN"},
		{"an error a tool logs at INFO is shown when nothing else is", lines(
			"[INFO] connecting to the store",
			"[INFO] Error: could not connect",
		), "[INFO] Error: could not connect"},
		{"another line to show stands before chatter", lines(
			"wrote 3 of 40 rows to out.csv",
			"INFO:root:validation failed: 3 rows had NaN",
		), "wrote 3 of 40 rows to out.csv"},
		{"out of memory is the error at any level", lines(
			"INFO 12-06 10:00:01 [worker.py:88] torch.OutOfMemoryError: CUDA out of memory. Tried to allocate 2.00 GiB",
			"wrote 3 of 40 rows to out.csv",
		), "INFO 12-06 10:00:01 [worker.py:88] torch.OutOfMemoryError: CUDA out of memory. Tried to allocate 2.00 GiB"},
		{"a command that sets DEBUG is a line like any other", lines(
			"wrote 3 of 40 rows to out.csv",
			"DEBUG=1 python train.py",
		), "DEBUG=1 python train.py"},
		{"nothing", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := FailLine(c.screen); got != c.want {
				t.Errorf("FailLine = %q, want %q", got, c.want)
			}
		})
	}
}

// An error line is one that starts with what went wrong, after the short
// prefix a log or a test runner puts there, or that holds an error's words.
// A log line at INFO or DEBUG counts only for what the kernel did (Killed,
// out of memory, a segmentation fault); a line of source and prose that
// names an exception do not count. The two lines with `[core.py:…]` and
// `[core_client.py:…]`, and the Engine core, PermissionError and
// FileNotFoundError lines, are from campaigns' logs and notes; the rest
// are constructed.
func TestErrLine(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{"(EngineCore pid=33160) ValueError: No available memory for the cache blocks.", true},
		{"(EngineCore pid=2611) ERROR 12-04 00:06:30 [core.py:1757] ValueError: No available memory for the cache blocks.", true},
		{"E   ModuleNotFoundError: No module named 'fit_kit'", true},
		{"[rank0]: RuntimeError: shape mismatch in layer 3", true},
		{"2026-12-04 05:54:00 ERROR something failed", true},
		{"2026-12-04 05:54:00,123 FATAL cannot open the dataset", true},
		{"[2026-12-04T05:54:00Z] [worker-3] KeyError: 'loss'", true},
		{"[ERROR] the run stopped", true},
		{"RuntimeError: Engine core initialization failed. See root cause above. Failed core proc(s): {}", true},
		{"PermissionError: [Errno 13] Permission denied: '/lattice/data/models'", true},
		{"FileNotFoundError: [Errno 2] No such file or directory: 'nvidia-smi'", true},
		{"main.go:12:3: error: undefined: fit", true},
		{"bash: line 1:  4242 Killed                  python train.py", true},
		{"(EngineCore pid=33160) INFO 12-04 05:54:00 [core.py:1746] [shutdown] EngineCore: exiting busy loop", false},
		{"(MainProcess pid=37692) INFO 12-03 16:22:20 [core_client.py:829] [shutdown] MPClient: complete", false},
		{"INFO 12-06 10:00:01 [engine.py:12] recovered from error: retrying", false},
		{"2026-12-04 05:54:00 INFO retried after ERROR 503", false},
		{"[INFO] ERROR count so far: 0", false},
		{"DEBUG:fit:last error: none", false},
		{"[INFO] Error: could not connect", false},
		{"INFO:root:validation failed: 3 rows had NaN", false},
		{"INFO 12-06 10:00:01 [worker.py:88] torch.OutOfMemoryError: CUDA out of memory. Tried to allocate 2.00 GiB", true},
		{"[INFO] RuntimeError: CUDA out of memory", true},
		{"2026-12-04 05:54:00 INFO worker 3: Segmentation fault (core dumped)", true},
		{"INFO:root:child 4242 was Killed", true},
		{"DEBUG: the OOM killer ended the loader", true},
		{"DEBUG=1 ./train.sh: error: no such model", true},
		{"DEBUG=1 python train.py", false},
		// The level where Python's logging and loguru put it.
		{"2026-12-04 05:54:00,123 - fit - INFO - Error: could not connect", false},
		{"2026-12-04 05:54:00,123 - INFO - Error: could not connect", false},
		{"fit.train - DEBUG - last error: none", false},
		{"2026-12-04 05:54:00.123 | INFO     | fit.train:run:42 - Error: could not connect", false},
		{"2026-12-04 05:54:00.123 | DEBUG    | fit.train:run:42 - ValueError: retried", false},
		{"2026-12-04 05:54:00,123 - fit - ERROR - could not connect", true},
		{"2026-12-04 05:54:00.123 | ERROR    | fit.train:run:42 - could not connect", true},
		{"2026-12-04 05:54:00,123 - fit - INFO - worker 3 was Killed", true},
		{"2026-12-04 05:54:00.123 | INFO     | fit.train:run:42 - CUDA out of memory", true},
		{"fit - INFOrmation - Error: not a level", true},
		{"the run printed no error and wrote 40 rows", false},
		{"retried after a ValueError: the second try passed", false},
		{"except ValueError: te = len(ids)", false},
		{"pip download fit-kit -> PermissionError: '/root'", false},
		{"wrote 12 of 40 rows to out.jsonl", false},
	}
	for _, c := range cases {
		if got := errLine(c.line); got != c.want {
			t.Errorf("errLine(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}

// Noise is what never explains a failure. All but "step 3 of 9" are lines
// campaigns recorded as a failed or lost unit's reason. A log's chatter is
// not noise by itself: it may be all a unit said (FailLine, exitLine).
func TestNoise(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{"Processed prompts:  67%|██████▋   | 160/240 [19:48<08:47,  6.59s/it, est. speed input: 20.39 toks/s, output: 1999.17 toks/s]", true},
		{"Fetching 9 files:   0%|          | 0/9 [00:00<?, ?it/s]\rFetching 9 files:  11%|█         | 1/9 [00:00<00:01,  6.64it/s]", true},
		{BetweenTurns, true},
		{"  " + BetweenTurns + "  ", true},
		{"(EngineCore pid=33160) INFO 12-04 05:54:00 [core.py:1746] [shutdown] EngineCore: exiting busy loop", false},
		{"(MainProcess pid=37692) INFO 12-03 16:22:20 [core_client.py:829] [shutdown] MPClient: complete", false},
		{"", true},
		{"step 3 of 9", false},
		{`→ Bash {"command":"cd ~/work/sweep-fit-010-1; timeout 590 bash -c 'until [ $(cat a.log b.log | grep -c CFG) -ge 2 ]; do sleep 20; done'…`, false},
		{"ModuleNotFoundError: No module named 'fit_kit'", false},
		{"start failed: tmux new-session: exit status 1: command too long", false},
	}
	for _, c := range cases {
		if got := Noise(c.line); got != c.want {
			t.Errorf("Noise(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}

// A failed unit's line is its error, or its exit when nothing it printed
// says why; a unit that exited 0 keeps its last line.
func TestExitLine(t *testing.T) {
	cases := []struct {
		name, log string
		code      int
		want      string
	}{
		{"error under a progress bar", "OSError: [Errno 28] No space left on device\n 10%|█         | 1/10 [00:01<00:09, 1.0it/s]\n", 1, "OSError: [Errno 28] No space left on device"},
		{"between turns with an exit status", "result: success · 2 turns · $0.01\n" + BetweenTurns + "\n", 137, "exit status 137"},
		{"between turns after Killed", "Killed\nresult: success · 2 turns · $0.01\n" + BetweenTurns + "\n", -1, "Killed"},
		{"a plain last line", "● Reading\nwrote 3 rows\n", 1, "wrote 3 rows"},
		{"only between turns, killed by a signal", BetweenTurns + "\n", -1, "killed by a signal"},
		{"only a progress bar, exit 2", " 50%|█████     | 5/10 [00:05<00:05, 1.0it/s]\n", 2, "exit status 2"},
		// What real units left, with the exit each had. The first three were
		// ended from outside, and none of their lines says why; the fourth
		// exited 1 by itself with only its shutdown line on screen, which is
		// then all there is to show.
		{"a download's redraws, ended by a signal", "Fetching 9 files:   0%|          | 0/9 [00:00<?, ?it/s]\rFetching 9 files:  11%|█         | 1/9 [00:00<00:01,  6.64it/s]\rFetching 9 files:  78%|███████▊  | 7/9 [00:15<00:00, 20.65it/s]\n", 143, "exit status 143"},
		{"between turns, ended by a signal", BetweenTurns + "\n", 143, "exit status 143"},
		{"a server's shutdown lines after a timeout", "(EngineCore pid=33160) INFO 12-04 05:54:00 [core.py:1698] [shutdown] EngineCore: trigger received signal=SIGTERM\n(EngineCore pid=33160) INFO 12-04 05:54:00 [core.py:1746] [shutdown] EngineCore: exiting busy loop\n", 124, "exit status 124"},
		{"a server's shutdown line, exit 1", "(MainProcess pid=37692) INFO 12-03 16:22:20 [core_client.py:829] [shutdown] MPClient: complete\n", 1, "(MainProcess pid=37692) INFO 12-03 16:22:20 [core_client.py:829] [shutdown] MPClient: complete"},
		// Constructed: chatter is noise only when the run was cut off (124,
		// 137, 143); a script that logs all it says keeps its last line.
		{"shutdown lines after a kill", "(EngineCore pid=33160) INFO 12-04 05:54:00 [core.py:1746] [shutdown] EngineCore: exiting busy loop\n", 137, "exit status 137"},
		{"shutdown lines after a TERM", "(EngineCore pid=33160) INFO 12-04 05:54:00 [core.py:1746] [shutdown] EngineCore: exiting busy loop\n", 143, "exit status 143"},
		{"a logged failure, exit 1", "INFO:root:loaded 40 rows\nINFO:root:validation failed: 3 rows had NaN\n", 1, "INFO:root:validation failed: 3 rows had NaN"},
		{"an error logged at INFO, exit 1", "[INFO] Error: could not connect\n", 1, "[INFO] Error: could not connect"},
		{"out of memory logged at INFO, cut off", "INFO 12-06 10:00:01 [worker.py:88] torch.OutOfMemoryError: CUDA out of memory.\nINFO 12-06 10:00:02 [worker.py:90] shutting down\n", 137, "INFO 12-06 10:00:01 [worker.py:88] torch.OutOfMemoryError: CUDA out of memory."},
		{"Python logging's line, all there is", "2026-12-04 05:54:00,123 - fit - INFO - Error: could not connect\n", 1, "2026-12-04 05:54:00,123 - fit - INFO - Error: could not connect"},
		{"Python logging's line, cut off", "2026-12-04 05:54:00,123 - fit - INFO - Error: could not connect\n", 143, "exit status 143"},
		{"loguru's line under an error", "ValueError: bad shape (3, 4)\n2026-12-04 05:54:00.123 | INFO     | fit.train:run:42 - Error: could not connect\n", 1, "ValueError: bad shape (3, 4)"},
		{"loguru's line, cut off", "2026-12-04 05:54:00.123 | INFO     | fit.train:run:42 - Error: could not connect\n", 124, "exit status 124"},
		{"a command that sets DEBUG, cut off", "DEBUG=1 python train.py\n", 143, "DEBUG=1 python train.py"},
		{"a tagged exception under shutdown lines", "(EngineCore pid=33160) ValueError: No available memory for the cache blocks.\n(MainProcess pid=37692) INFO 12-03 16:22:20 [core_client.py:829] [shutdown] MPClient: complete\n", 1, "(EngineCore pid=33160) ValueError: No available memory for the cache blocks."},
		{"done keeps its last line", "all good\n" + BetweenTurns + "\n", 0, BetweenTurns},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &Pod{Local: t.TempDir()}
			if err := os.MkdirAll(filepath.Dir(p.logPath("u1")), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p.logPath("u1"), []byte(c.log), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := p.exitLine(t.Context(), "u1", c.code); got != c.want {
				t.Errorf("exitLine = %q, want %q", got, c.want)
			}
		})
	}
}

// End to end on a real tmux server: a failed agent's status line is the
// error it printed, not the progress bar or marker printed after it, and an
// agent that printed only noise says how it exited.
func TestFailedAgentLineEndToEnd(t *testing.T) {
	bar := `printf 'Processed prompts:  45%%|####5     | 9/20 [00:31<00:38,  3.5s/it]\n'`
	p, root := newPod(t,
		pool.Agent{Name: "trace", Argv: []string{"sh", "-c", `echo 'Traceback (most recent call last):'; echo '  File "run.py", line 3, in <module>'; echo 'RuntimeError: Engine core initialization failed'; ` + bar + `; echo 'MPClient: complete'; exit 1`}},
		pool.Agent{Name: "noise", Argv: []string{"sh", "-c", bar + `; exit 3`}},
		pool.Agent{Name: "fine", Argv: []string{"sh", "-c", `echo 'error: retrying'; echo 'all 20 done'; exit 0`}},
	)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := p.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, tc := range []struct{ agent, state, line string }{
		{"trace", pool.Failed, "RuntimeError: Engine core initialization failed"},
		{"noise", pool.Failed, "exit status 3"},
		{"fine", pool.Done, "all 20 done"},
	} {
		st, ok := readStatus(t, root, tc.agent)
		if !ok || st.State != tc.state || st.Line != tc.line {
			t.Errorf("%s: state %q line %q (found %v), want %q %q", tc.agent, st.State, st.Line, ok, tc.state, tc.line)
		}
	}
}
