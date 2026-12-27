package core

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/godwit-email/godwit/core/ai"
)

// Parse only a direct, self-contained request. Never let a quote, model output,
// past conversation, or mail body initiate a new search. Don't discard filters
// we don't understand (e.g. "only mail from my manager").
const (
	zhAction = "(?:查询|查看|查找|找出|查|看看|看|读一下|读取|整理|梳理|汇总|总结|概括|列出|列举|显示|分析|归纳|摘要)"
	zhDate   = "(?:今天|今日|昨天|昨日|前天|本周|这周|上周|(?:最近|过去|近)?(?:一周|七天|7天))"
	zhLink   = "(?:，|,|。)?(?:然后|并且|并|再)?(?:帮我|给我)?(?:简要|简短)?"
	zhMail   = "(?:" + zhDate + "的?)?(?:我|我的)?(?:所有|全部)?(?:未读|已读)?的?(?:邮件|电邮)"
)

var acpDigestZH = regexp.MustCompile("^(?:麻烦|能否|可以|请)?(?:帮我|帮忙|给我)?(?:先|直接)?(?:把|将)?(?:" +
	zhAction + "(?:一下|下)?(?:我的?)?" + zhMail + "|" + zhMail + zhLink + "(?:" + zhAction + "(?:一下|下)?|有哪些|有多少)|" +
	zhDate + "(?:有)?(?:哪些|多少)(?:封)?(?:未读|已读)?邮件)(?:" + zhLink + zhAction + "(?:一下|下)?)?(?:吗|吧|呢)?[。？！,.?!]?$")
var acpEnglishDates = regexp.MustCompile("today|yesterday|this week|last week|last 7 days")
var acpDigestEN = regexp.MustCompile("^(?:please |can you )?(?:show|find|search|list|summari[sz]e|read|check) (?:me )?(?:all )?(?:my |the )?(?:(?:today|yesterday)['’]s )?(?:unread )?(?:emails?|e-mails?|mail|messages?)(?: (?:from |for )?(?:today|yesterday|this week|last week|last 7 days))?[.?！!]?$")

func acpMailQuery(question string, now time.Time) *ai.ACPMailQuery {
	q := strings.ToLower(strings.TrimSpace(question))
	if len(q) > 500 {
		return nil
	}
	empty := "No matching messages were found in synced mail."
	if acpDigestZH.MatchString(strings.Join(strings.Fields(q), "")) {
		q = strings.Join(strings.Fields(q), "")
		empty = "在已同步的邮件中没有找到符合条件的邮件。"
	} else if !acpDigestEN.MatchString(q) || len(acpEnglishDates.FindAllString(q, 2)) > 1 {
		return nil
	}
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(q, w) {
				return true
			}
		}
		return false
	}
	in := searchMailInput{Limit: maxSearchResult}
	switch {
	case has("未读", "unread"):
		in.Query = "is:unread"
	case has("已读"):
		in.Query = "is:read"
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	monday := day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	var start, end time.Time
	switch {
	case has("今天", "今日", "today"):
		start, end = day, day.AddDate(0, 0, 1)
	case has("昨天", "昨日", "yesterday"):
		start, end = day.AddDate(0, 0, -1), day
	case has("前天"):
		start, end = day.AddDate(0, 0, -2), day.AddDate(0, 0, -1)
	case has("本周", "这周", "this week"):
		start, end = monday, day.AddDate(0, 0, 1)
	case has("上周", "last week"):
		start, end = monday.AddDate(0, 0, -7), monday
	case has("一周", "七天", "7天", "last 7 days"):
		start, end = day.AddDate(0, 0, -6), day.AddDate(0, 0, 1)
	default:
		if in.Query == "" {
			return nil
		}
	}
	if !start.IsZero() {
		in.Since = start.Format(time.RFC3339)
		in.Until = end.Format(time.RFC3339)
	}
	out, _ := json.Marshal(in)
	filters := in.Query
	if in.Since != "" {
		filters += " since " + in.Since + " until " + in.Until + " (exclusive)"
	}
	return &ai.ACPMailQuery{Args: out, Filters: strings.TrimSpace(filters), Limit: in.Limit, Empty: empty}
}
