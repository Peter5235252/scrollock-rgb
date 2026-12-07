package main

import (
	"encoding/binary"
	"io"
	"os"
	"strconv"
	"time"
)

// MonitorKind identifies a message from an evdev monitor goroutine.
type MonitorKind int

const (
	MonitorScroll MonitorKind = iota
	MonitorLock
	MonitorClosed
)

// MonitorMsg carries a Kind and a node: the input name for Scroll/Lock, the
// event node path for Closed.
type MonitorMsg struct {
	Kind MonitorKind
	Node string
}

// eventSize is the size of struct input_event: 24 bytes on 64-bit Linux and
// 16 bytes on 32-bit (the timeval at the front is pointer-sized).
var eventSize = func() int {
	if strconv.IntSize == 64 {
		return 24
	}
	return 16
}()

// monitorEventNode reads one evdev node and reports ScrollLock/Caps/Num key
// presses.
func monitorEventNode(path, input string, tx chan<- MonitorMsg) {
	file, err := os.Open(path)
	if err != nil {
		time.Sleep(500 * time.Millisecond)
		tx <- MonitorMsg{MonitorClosed, path}
		return
	}
	defer file.Close()
	buf := make([]byte, eventSize)
	for {
		if _, err := io.ReadFull(file, buf); err != nil {
			break
		}
		off := eventSize - 8
		evType := binary.LittleEndian.Uint16(buf[off:])
		evCode := binary.LittleEndian.Uint16(buf[off+2:])
		evValue := int32(binary.LittleEndian.Uint32(buf[off+4:]))
		// EV_KEY, value 1 == press.
		if evType == evKey && evValue == 1 {
			switch evCode {
			case keyScrolllock:
				tx <- MonitorMsg{MonitorScroll, input}
			case keyCapslock, keyNumlock:
				tx <- MonitorMsg{MonitorLock, input}
			}
		}
	}
	time.Sleep(250 * time.Millisecond)
	tx <- MonitorMsg{MonitorClosed, path}
}

// syncMonitors keeps one goroutine per event node of the wanted keyboards.
func syncMonitors(targets []*Keyboard, monitored map[string]bool, tx chan MonitorMsg) {
	desired := map[string]bool{}
	for _, t := range targets {
		for _, ev := range t.events {
			desired[ev] = true
		}
	}
	for p := range monitored {
		if !desired[p] {
			delete(monitored, p)
		}
	}
	for _, t := range targets {
		for _, ev := range t.events {
			if !monitored[ev] {
				monitored[ev] = true
				go monitorEventNode(ev, t.input, tx)
			}
		}
	}
}

func drainMonitorMessages(rx chan MonitorMsg, intents map[string]bool, lastToggle map[string]time.Time, monitored map[string]bool) {
	for {
		var msg MonitorMsg
		select {
		case msg = <-rx:
		default:
			return
		}
		switch msg.Kind {
		case MonitorScroll:
			now := time.Now()
			if t, ok := lastToggle[msg.Node]; ok && now.Sub(t) < 120*time.Millisecond {
				continue
			}
			lastToggle[msg.Node] = now
			intended, ok := intents[msg.Node]
			if !ok {
				v, found := loadIntended(msg.Node)
				if !found {
					v = true
				}
				intended = v
			}
			intended = !intended
			intents[msg.Node] = intended
			saveIntended(msg.Node, intended)
		case MonitorLock:
		case MonitorClosed:
			delete(monitored, msg.Node)
		}
	}
}

func drainFollowMessages(rx chan MonitorMsg, states map[string]*FollowState, monitored map[string]bool) {
	for {
		var msg MonitorMsg
		select {
		case msg = <-rx:
		default:
			return
		}
		switch msg.Kind {
		case MonitorScroll:
			if st, ok := states[msg.Node]; ok {
				st.scrollUntil = time.Now().Add(250 * time.Millisecond)
			}
		case MonitorLock:
			if st, ok := states[msg.Node]; ok {
				st.lockUntil = time.Now().Add(400 * time.Millisecond)
			}
		case MonitorClosed:
			delete(monitored, msg.Node)
		}
	}
}
