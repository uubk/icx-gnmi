package session

import "strings"

// A switch with "logging console" prints a log message as a line end, the
// message and a line end ("\r\nSYSLOG: <14>... \r\n"), wherever the console
// stands: after a whole line, at a prompt, which it does not show again,
// or in the middle of a line it prints, which it goes on with after the
// message. An ICX6430 on 08.0.30u printed all 98 messages of a boot so,
// one batch of ten after the first eight characters of an echo. Taken out
// with both its line ends, a message leaves the text as it is without it.

// unlogged is text, without carriage returns, without the log messages
// that stand whole in it, and those messages. A message whose end is still
// to come stays.
func unlogged(text string) (string, []string) {
	if !strings.Contains(text, logMark) {
		return text, nil
	}
	var clean strings.Builder
	var logs []string
	for {
		at := logStart(text)
		if at < 0 {
			break
		}
		mark := at + strings.Index(text[at:], logMark)
		end := strings.IndexByte(text[mark:], '\n')
		if end < 0 {
			break
		}
		clean.WriteString(text[:at])
		logs = append(logs, strings.TrimRight(text[mark:mark+end], " "))
		text = text[mark+end+1:]
	}
	clean.WriteString(text)
	return clean.String(), logs
}

// logStart is where the first log message of text starts, with the line
// end before it, or -1: a message starts a line.
func logStart(text string) int {
	if strings.HasPrefix(text, logMark) {
		return 0
	}
	return strings.Index(text, "\n"+logMark)
}
