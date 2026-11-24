// Command driver is the terminal client for the ltms-driver daemon.
//
//	driver chat                  interactive REPL, with live lifecycle events
//	driver send "…"              one message
//	driver status                where the window stands right now
//	driver watch                 tail the lifecycle event stream
//	driver handoff [reason]      force a window transition
//	driver model [provider:id]   show or switch the model
//	driver cost                  the economics report
//	driver verify                check every node the log lists against its name
//	driver log [session]          dump the raw DAG
//	driver open                  open the web UI
//
// It holds no state of its own: everything is an HTTP call to the daemon, which
// is why the browser and the terminal can drive the same window at once.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

var addr = envOr("DRIVER_ADDR", "http://127.0.0.1:8178")

const (
	dim   = "\033[2m"
	bold  = "\033[1m"
	blue  = "\033[34m"
	green = "\033[32m"
	amber = "\033[33m"
	red   = "\033[31m"
	off   = "\033[0m"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"status"}
	}
	if strings.HasPrefix(args[0], "-addr=") {
		addr = strings.TrimPrefix(args[0], "-addr=")
		args = args[1:]
	}
	cmd, rest := args[0], args[1:]

	var err error
	switch cmd {
	case "status":
		err = status()
	case "send":
		err = send(strings.Join(rest, " "))
	case "chat":
		err = chat()
	case "watch":
		err = watch(nil)
	case "handoff":
		err = handoff(strings.Join(rest, " "))
	case "model":
		err = model(rest)
	case "models":
		err = getPretty("/api/models")
	case "inject":
		err = inject(strings.Join(rest, " "))
	case "cost":
		err = cost()
	case "balance":
		err = balance()
	case "verify":
		err = verify()
	case "log":
		q := ""
		if len(rest) > 0 {
			q = "?session=" + rest[0]
		}
		err = getPretty("/api/log" + q)
	case "sessions":
		err = getPretty("/api/sessions")
	case "transcript":
		err = getPretty("/api/transcript")
	case "open":
		err = exec.Command("xdg-open", addr).Start()
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%sdriver: %v%s\n", red, err, off)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`driver — terminal client for the ltms-driver daemon

  driver status                  where the context window stands
  driver chat                    interactive session (ctrl-d to leave)
  driver send "text"             one message
  driver watch                   tail lifecycle events
  driver handoff [reason]        force a window transition now
  driver model [provider:id]     show or switch the model
  driver models                  the catalog, with windows and prices
  driver inject "text"           queue an operator line for the next turn
  driver cost                    economics: $/hour, API vs subscription
  driver balance                 calibrate the price table against the invoice
  driver verify                  check every node the log lists against its name
  driver log [session]           raw DAG nodes
  driver sessions                every session in the DAG, with its lineage
  driver transcript              the current window's messages
  driver open                    open the web UI

  DRIVER_ADDR (default http://127.0.0.1:8178) or -addr=… as the first argument.
`)
}

// ---------------------------------------------------------------- transport

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// get GETs path and decodes the daemon's JSON answer into out, or prints it when out is nil.
//
// ⛔ AN ANSWER OUTSIDE 2xx IS AN ERROR, and main turns it into a non-zero exit. This function used to decode the
// body whatever the status said, so a refusal or a failure that came back as JSON read as an empty success: on a
// 500, `driver verify` printed PASS over zero nodes and `driver cost` said no calls had been recorded, and every one
// of these commands exited 0.
func get(path string, out any) error {
	_, err := fetch(path, out)
	return err
}

// fetch is get for a route that answers a status outside 2xx WITH A REPORT: a status listed in reports is decoded
// like a 2xx and returned, so the caller judges the report and the status together. /api/verify is that route
// (409 and the report when the store fails its check).
func fetch(path string, out any, reports ...int) (int, error) {
	resp, err := http.Get(addr + path)
	if err != nil {
		return 0, fmt.Errorf("%w (is driverd running?)", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if !is2xx(resp.StatusCode) && !slices.Contains(reports, resp.StatusCode) {
		return resp.StatusCode, answerError(resp.StatusCode, b)
	}
	if out == nil {
		fmt.Println(string(b))
		return resp.StatusCode, nil
	}
	return resp.StatusCode, json.Unmarshal(b, out)
}

func is2xx(code int) bool { return code >= 200 && code <= 299 }

// answerError is what an answer outside 2xx says: the daemon's own {"error": …} when it sent one, and otherwise the
// status and the body.
func answerError(code int, raw []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	if e.Error != "" {
		return fmt.Errorf("%s", e.Error)
	}
	return fmt.Errorf("http %d: %s", code, bytes.TrimSpace(raw))
}

func post(path string, body, out any) error {
	b, _ := json.Marshal(body)
	resp, err := http.Post(addr+path, "application/json", bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("%w (is driverd running?)", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if !is2xx(resp.StatusCode) {
		return answerError(resp.StatusCode, raw)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func getPretty(path string) error {
	var v any
	if err := get(path, &v); err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// ---------------------------------------------------------------- types

type budget struct {
	Window     int     `json:"window"`
	LastPrompt int     `json:"last_prompt_tokens"`
	LastOutput int     `json:"last_output_tokens"`
	Used       int     `json:"used"`
	Remaining  int     `json:"remaining"`
	Pressure   float64 `json:"pressure"`
	Peak       float64 `json:"peak_pressure"`
	Measured   bool    `json:"measured"`
	NoticeAt   float64 `json:"notice_at"`
	WarnAt     float64 `json:"warn_at"`
	HandoffAt  float64 `json:"handoff_at"`
}

type statusPayload struct {
	Status struct {
		Lineage   string  `json:"lineage"`
		Session   string  `json:"session"`
		Ordinal   int     `json:"ordinal"`
		Model     string  `json:"model"`
		Iter      int     `json:"iter"`
		Messages  int     `json:"messages"`
		Budget    budget  `json:"budget"`
		Head      string  `json:"head"`
		Parent    string  `json:"parent"`
		Handoffs  int     `json:"handoffs"`
		SpendUSD  float64 `json:"spend_usd"`
		UptimeSec int     `json:"uptime_sec"`
		Busy      bool    `json:"busy"`
		Workspace string  `json:"workspace"`
		PricedAt  string  `json:"priced_at"`
		Priced    string  `json:"price_confidence"`
	} `json:"status"`
	Tools []string `json:"tools"`
	Now   string   `json:"now"`
}

type iterResult struct {
	Session   string  `json:"session"`
	Iter      int     `json:"iter"`
	Text      string  `json:"text"`
	Steps     int     `json:"steps"`
	ToolCalls int     `json:"tool_calls"`
	CostUSD   float64 `json:"cost_usd"`
	Budget    budget  `json:"budget"`
	HandedOff bool    `json:"handed_off"`
	Injected  string  `json:"injected"`
	Truncated bool    `json:"truncated"`
	MaxOutput int     `json:"max_output"`
	QueuedMS  int64   `json:"queued_ms"`
	Handoff   *struct {
		Reason      string `json:"reason"`
		FromSession string `json:"from_session"`
		ToSession   string `json:"to_session"`
		Tokens      int    `json:"tokens"`
		Authored    bool   `json:"authored"`
		Path        string `json:"path"`
		Ordinal     int    `json:"ordinal"`
	} `json:"handoff"`
}

// ---------------------------------------------------------------- commands

func status() error {
	var st statusPayload
	if err := get("/api/status", &st); err != nil {
		return err
	}
	s := st.Status
	b := s.Budget
	fmt.Printf("%slineage%s   %s\n", dim, off, s.Lineage)
	fmt.Printf("%ssession%s   %s  %swindow #%d%s\n", dim, off, s.Session, bold, s.Ordinal, off)
	fmt.Printf("%smodel%s     %s  %s(priced %s, %s)%s\n", dim, off, s.Model, dim, s.PricedAt, s.Priced, off)
	fmt.Printf("%swindow%s    %s  %d/%d tokens, %d left\n", dim, off, bar(b), b.Used, b.Window, b.Remaining)
	if !b.Measured {
		fmt.Printf("%s          (no measurement yet — nothing has been sent in this window)%s\n", dim, off)
	}
	fmt.Printf("%siter%s      %d   %smessages%s %d   %shandoffs%s %d   %sspend%s $%.4f\n",
		dim, off, s.Iter, dim, off, s.Messages, dim, off, s.Handoffs, dim, off, s.SpendUSD)
	fmt.Printf("%shead%s      %s\n", dim, off, short(s.Head))
	if s.Parent != "" {
		fmt.Printf("%sparent%s    %s %s(handoff node of the previous window)%s\n", dim, off, short(s.Parent), dim, off)
	}
	fmt.Printf("%stools%s     %s\n", dim, off, strings.Join(st.Tools, " "))
	if s.Busy {
		fmt.Printf("%sbusy — an iteration is in flight%s\n", amber, off)
	}
	return nil
}

func bar(b budget) string {
	const width = 28
	filled := int(b.Pressure * width)
	if filled > width {
		filled = width
	}
	color := green
	if b.Pressure >= b.WarnAt {
		color = amber
	}
	if b.Pressure >= b.HandoffAt {
		color = red
	}
	return fmt.Sprintf("%s[%s%s]%s %3d%%", color, strings.Repeat("=", filled),
		strings.Repeat(".", width-filled), off, int(b.Pressure*100))
}

func short(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

func send(text string) error {
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("nothing to send")
	}
	var res iterResult
	if err := post("/api/message", map[string]string{"text": text}, &res); err != nil {
		return err
	}
	printResult(res)
	return nil
}

func printResult(res iterResult) {
	if res.Injected != "" {
		fmt.Printf("%s%s%s\n", amber, res.Injected, off)
	}
	fmt.Printf("%s\n", res.Text)
	if res.Truncated {
		fmt.Printf("%s  ✂ CUT: this answer stopped at max_tokens=%d, mid-sentence. "+
			"Ask for less, or raise max_output in driver.json.%s\n", amber, res.MaxOutput, off)
	}
	queued := ""
	if res.QueuedMS > 250 {
		queued = fmt.Sprintf(" · queued %dms", res.QueuedMS)
	}
	fmt.Printf("%s  %s · iter %d · %d steps · %d tool calls · $%.5f%s%s\n",
		dim, bar(res.Budget), res.Iter, res.Steps, res.ToolCalls, res.CostUSD, queued, off)
	if res.HandedOff && res.Handoff != nil {
		h := res.Handoff
		fmt.Printf("%s  ⟿ HANDOFF (%s): window #%d %s → %s · %d tokens carried · authored=%v%s\n",
			amber, h.Reason, h.Ordinal, short(h.FromSession), short(h.ToSession), h.Tokens, h.Authored, off)
		fmt.Printf("%s    %s%s\n", dim, h.Path, off)
	} else if res.HandedOff {
		fmt.Printf("%s  ⟿ handed off mid-iteration%s\n", amber, off)
	}
}

func chat() error {
	var st statusPayload
	if err := get("/api/status", &st); err != nil {
		return err
	}
	fmt.Printf("%sltms-driver chat — %s · window #%d · %d tok%s\n", dim, st.Status.Model, st.Status.Ordinal, st.Status.Budget.Window, off)
	fmt.Printf("%s/status /handoff /model X /cost /quit · ctrl-d to leave%s\n\n", dim, off)

	stop := make(chan struct{})
	go func() { _ = watch(stop) }() // live lifecycle events alongside the REPL
	defer close(stop)

	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1024*1024), 1024*1024)
	for {
		fmt.Printf("%s>%s ", blue, off)
		if !in.Scan() {
			fmt.Println()
			return nil
		}
		line := strings.TrimSpace(in.Text())
		if line == "" {
			continue
		}
		switch {
		case line == "/quit" || line == "/exit":
			return nil
		case line == "/status":
			replErr(status())
			continue
		case line == "/cost":
			replErr(cost())
			continue
		case strings.HasPrefix(line, "/handoff"):
			replErr(handoff(strings.TrimSpace(strings.TrimPrefix(line, "/handoff"))))
			continue
		case strings.HasPrefix(line, "/model"):
			replErr(model(strings.Fields(strings.TrimPrefix(line, "/model"))))
			continue
		case strings.HasPrefix(line, "/inject"):
			replErr(inject(strings.TrimSpace(strings.TrimPrefix(line, "/inject"))))
			continue
		}
		var res iterResult
		if err := post("/api/message", map[string]string{"text": line}, &res); err != nil {
			fmt.Fprintf(os.Stderr, "%s%v%s\n", red, err, off)
			continue
		}
		printResult(res)
	}
}

// replErr prints a REPL command's error, which the REPL survives: the command printed nothing of its own.
func replErr(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s%v%s\n", red, err, off)
	}
}

// watch tails the SSE stream. Only lifecycle-relevant events are printed: the
// point of the terminal view is to see the WINDOW move, not to mirror the text.
func watch(stop <-chan struct{}) error {
	req, _ := http.NewRequest("GET", addr+"/api/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// An answer outside 2xx carries no event: scanning it would end at once and exit 0, as if the stream had run.
	if !is2xx(resp.StatusCode) {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		return answerError(resp.StatusCode, raw)
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		select {
		case <-stop:
			return nil
		default:
		}
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev struct {
			Type string          `json:"type"`
			TS   string          `json:"ts"`
			Text string          `json:"text"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "threshold", "handoff_start", "handoff_done", "session_start", "session_end", "error", "injection", "truncated":
			t := ""
			if len(ev.TS) >= 19 {
				t = ev.TS[11:19]
			}
			color := amber
			if ev.Type == "error" {
				color = red
			}
			fmt.Printf("\r%s%s %-14s %s%s\n", color, t, ev.Type, ev.Text, off)
		case "tool_call":
			fmt.Printf("\r%s           → %s%s\n", dim, ev.Text, off)
		case "subagent_start":
			fmt.Printf("\r%s           ⤷ subagent: %s%s\n", dim, truncate(ev.Text, 90), off)
		}
	}
	return sc.Err()
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func handoff(reason string) error {
	var info struct {
		Reason      string `json:"reason"`
		FromSession string `json:"from_session"`
		ToSession   string `json:"to_session"`
		Tokens      int    `json:"tokens"`
		Authored    bool   `json:"authored"`
		Clipped     bool   `json:"clipped"`
		Path        string `json:"path"`
		Doc         string `json:"doc"`
		Ordinal     int    `json:"ordinal"`
	}
	if err := post("/api/handoff", map[string]string{"reason": reason}, &info); err != nil {
		return err
	}
	fmt.Printf("%swindow #%d %s → %s%s\n", bold, info.Ordinal, short(info.FromSession), short(info.ToSession), off)
	fmt.Printf("%sreason %s · %d tokens · authored=%v · clipped=%v%s\n%s\n",
		dim, info.Reason, info.Tokens, info.Authored, info.Clipped, off, info.Path)
	fmt.Printf("\n%s%s%s\n", dim, info.Doc, off)
	return nil
}

func model(args []string) error {
	if len(args) == 0 || args[0] == "" {
		var st statusPayload
		if err := get("/api/status", &st); err != nil {
			return err
		}
		fmt.Println(st.Status.Model)
		return nil
	}
	var out map[string]any
	if err := post("/api/model", map[string]string{"model": args[0]}, &out); err != nil {
		return err
	}
	fmt.Printf("model → %s (window %v)\n", args[0], out["budget"].(map[string]any)["window"])
	return nil
}

func inject(text string) error {
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("nothing to inject")
	}
	return post("/api/inject", map[string]string{"text": text}, nil)
}

func verify() error {
	var rep struct {
		Nodes        int      `json:"nodes"`
		Blobs        int      `json:"blobs"`
		Sessions     int      `json:"sessions"`
		Lineages     int      `json:"lineages"`
		HashMismatch []string `json:"hash_mismatch"`
		MissingObj   []string `json:"missing_object"`
		DanglingEdge []string `json:"dangling_edge"`
	}
	// /api/verify answers 409 WITH the report when the store fails its check; any other status outside 2xx is the
	// daemon's error and fetch returns it.
	code, err := fetch("/api/verify", &rep, http.StatusConflict)
	if err != nil {
		return err
	}
	// ⛔ THE REPORT AND THE STATUS BOTH DECIDE. A failing report is a FAIL whatever the status, and a 409 over a
	// report with no failure in it is a disagreement, not a PASS.
	ok := len(rep.HashMismatch) == 0 && len(rep.MissingObj) == 0 && len(rep.DanglingEdge) == 0 && is2xx(code)
	mark, color := "PASS", green
	if !ok {
		mark, color = "FAIL", red
	}
	fmt.Printf("%s%s%s  %d nodes · %d blobs · %d sessions · %d lineages\n",
		color, mark, off, rep.Nodes, rep.Blobs, rep.Sessions, rep.Lineages)
	for _, h := range rep.HashMismatch {
		fmt.Printf("  %shash mismatch%s %s\n", red, off, h)
	}
	for _, h := range rep.MissingObj {
		fmt.Printf("  %smissing object%s %s\n", red, off, h)
	}
	for _, h := range rep.DanglingEdge {
		fmt.Printf("  %sdangling edge%s %s\n", red, off, h)
	}
	if !ok {
		// main prints this and exits 1: a FAIL that exits 0 reads as a pass to anything that runs this command.
		return fmt.Errorf("verify FAILED (http %d): %d hash mismatch(es), %d missing object(s), %d dangling edge(s)",
			code, len(rep.HashMismatch), len(rep.MissingObj), len(rep.DanglingEdge))
	}
	// ⛔ ONLY WHAT WAS CHECKED. The daemon reads the nodes log.jsonl lists and nothing else: a log cut short, a
	// removed log, a node file the log does not list and a node rewritten under a new name with its log line, its
	// file keeping its old name in its own name field, all pass. This line used to say that the log was appended to,
	// not rewritten. Nor may it say that every parent they name is one of them: over a node rewritten that way with a
	// child, the child names the old name, which the log no longer lists, and only the rewritten file carries it.
	fmt.Printf("%severy node the log lists hashes to the name the log gives it, and every parent they name is the "+
		"name one of their files carries; this does not show that the log is complete or unchanged%s\n", dim, off)
	return nil
}

type rollup struct {
	Key          string  `json:"key"`
	Calls        int     `json:"calls"`
	InputTokens  int     `json:"input_tokens"`
	CachedTokens int     `json:"cached_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
	LatencyMS    int64   `json:"latency_ms"`
}

func cost() error {
	var e struct {
		Total               rollup   `json:"total"`
		ByModel             []rollup `json:"by_model"`
		BySession           []rollup `json:"by_session"`
		ByKind              []rollup `json:"by_kind"`
		ByTier              []rollup `json:"by_price_tier"`
		LegacyPriced        int      `json:"legacy_priced_samples"`
		WallSec             float64  `json:"wall_sec"`
		USDPerHour          float64  `json:"usd_per_hour"`
		SubMonth            float64  `json:"subscription_usd_per_month"`
		SubHours            float64  `json:"subscription_hours_per_month"`
		SubPerHour          float64  `json:"subscription_usd_per_hour"`
		BreakevenHours      float64  `json:"breakeven_hours_per_month"`
		ProjectedMonthlyUSD float64  `json:"projected_monthly_usd"`
		HandoffPct          float64  `json:"handoff_overhead_pct"`
		SubagentPct         float64  `json:"subagent_pct"`
		Samples             int      `json:"samples"`
	}
	if err := get("/api/cost", &e); err != nil {
		return err
	}
	if e.Samples == 0 {
		fmt.Println("no API calls recorded yet")
		return nil
	}
	fmt.Printf("%s%d calls · %s in (%s cached) · %s out · %s wall%s\n", bold,
		e.Total.Calls, k(e.Total.InputTokens), k(e.Total.CachedTokens), k(e.Total.OutputTokens),
		(time.Duration(e.WallSec) * time.Second).Round(time.Second), off)
	fmt.Printf("%stotal   $%.4f      rate  $%.4f/hour%s\n\n", bold, e.Total.CostUSD, e.USDPerHour, off)

	section := func(name string, rs []rollup) {
		fmt.Printf("%s%s%s\n", dim, name, off)
		for _, r := range rs {
			fmt.Printf("  %-34s %4d calls  %8s in %8s out  $%.5f\n",
				r.Key, r.Calls, k(r.InputTokens), k(r.OutputTokens), r.CostUSD)
		}
		fmt.Println()
	}
	section("by model", e.ByModel)
	section("by kind", e.ByKind)
	section("by price tier", e.ByTier)
	if len(e.BySession) <= 12 {
		section("by session (one per context window)", e.BySession)
	}

	fmt.Printf("%slifecycle overhead%s  handoffs %.1f%% of spend · subagents %.1f%%\n\n", dim, off, e.HandoffPct, e.SubagentPct)
	if e.LegacyPriced > 0 {
		fmt.Printf("%s%d of %d samples were priced before the catalog was verified against the vendors.\n"+
			"Their cost is the old table's claim and is NOT repriced here — rewriting a recorded\nfigure would destroy the evidence that it was ever wrong.%s\n\n",
			amber, e.LegacyPriced, e.Samples, off)
	}
	fmt.Printf("%sagainst a seat%s\n", dim, off)
	fmt.Printf("  subscription       $%.2f/month at %.0f h/month = $%.2f/hour\n", e.SubMonth, e.SubHours, e.SubPerHour)
	fmt.Printf("  this rate          $%.4f/hour → $%.2f/month at %.0f h\n", e.USDPerHour, e.ProjectedMonthlyUSD, e.SubHours)
	fmt.Printf("  breakeven          %.0f hours/month of driving at this rate\n", e.BreakevenHours)
	fmt.Printf("%s  the rate is measured on wall clock between the first and last API call —\n"+
		"  thinking time is charged by a subscription and free on the API, and that is\n"+
		"  most of the difference. Prices come from the catalog; check their date.%s\n", dim, off)
	return nil
}

// balance is the calibration check: the price table against the invoice.
func balance() error {
	var b struct {
		Supported     bool     `json:"supported"`
		Provider      string   `json:"provider"`
		Start         *float64 `json:"start_balance"`
		Now           *float64 `json:"now_balance"`
		MeasuredSpend *float64 `json:"measured_spend"`
		ComputedSpend float64  `json:"computed_spend"`
		LineageSpend  float64  `json:"lineage_spend"`
		Ratio         *float64 `json:"measured_over_computed"`
		Resolution    float64  `json:"resolution_usd"`
		BelowRes      bool     `json:"below_resolution"`
		Note          string   `json:"note"`
	}
	// A POST: the daemon calls the provider with the API key for it, so it does
	// not answer a GET, which any web page could make it send.
	if err := post("/api/balance", struct{}{}, &b); err != nil {
		return err
	}
	if !b.Supported {
		fmt.Printf("%s%s: %s%s\n", dim, b.Provider, b.Note, off)
		fmt.Printf("  computed, this provider    $%.5f\n", b.ComputedSpend)
		fmt.Printf("  computed, whole lineage    $%.5f  %s(all providers)%s\n", b.LineageSpend, dim, off)
		return nil
	}
	fmt.Printf("%s%s account%s\n", bold, b.Provider, off)
	if b.Start != nil {
		fmt.Printf("  balance when lineage opened $%.4f\n", *b.Start)
	}
	fmt.Printf("  balance now                 $%.4f\n", *b.Now)
	if b.MeasuredSpend != nil {
		fmt.Printf("  measured spend (delta)      $%.5f  %s(+/- $%.3f, the endpoint's resolution)%s\n",
			*b.MeasuredSpend, dim, b.Resolution/2, off)
	}
	fmt.Printf("  computed, this provider     $%.5f\n", b.ComputedSpend)
	if b.LineageSpend != b.ComputedSpend {
		fmt.Printf("  computed, whole lineage     $%.5f  %s(other providers are NOT in the delta above)%s\n",
			b.LineageSpend, dim, off)
	}
	if b.Ratio != nil {
		color := green
		if *b.Ratio < 0.8 || *b.Ratio > 1.25 {
			color = red
		}
		fmt.Printf("  %smeasured / computed         %.2f%s\n", color, *b.Ratio, off)
	}
	note := b.Note
	if b.BelowRes {
		fmt.Printf("%s  %s%s\n", amber, note, off)
		return nil
	}
	fmt.Printf("%s  %s%s\n", dim, note, off)
	return nil
}

func k(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprintf("%.1fk", float64(n)/1000)
}
