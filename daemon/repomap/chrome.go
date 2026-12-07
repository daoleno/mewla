package repomap

import "strings"

// The page's own words (headings, labels, the footer) are English, one
// source. A map written for a person in another language says so in
// map.json's language field; for the languages below the page swaps those
// words, the rest stays English. Keys name the labels in page.html.
const (
	langEnglish = "en"
	langZhCN    = "zh-CN"
)

// pageLanguage maps map.json's language to the language the page speaks.
// Missing or unknown means English.
func pageLanguage(language string) string {
	switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(language), "_", "-")) {
	case "zh", "zh-cn", "zh-hans", "zh-hans-cn":
		return langZhCN
	}
	return langEnglish
}

// chromeTable is the label table for a page language; nil for English.
func chromeTable(lang string) map[string]string {
	if lang == langZhCN {
		return chromeZhCN
	}
	return nil
}

var chromeZhCN = map[string]string{
	"title_suffix":        "代码地图",
	"layer_other":         "其他",
	"layer_modules":       "模块",
	"eyebrow":             "代码仓库地图",
	"tab_overview":        "概览",
	"tab_architecture":    "架构",
	"tab_flows":           "流程",
	"tab_change":          "变化",
	"tab_start":           "从哪读起",
	"switch_theme":        "切换主题",
	"badge_observed":      "实测",
	"badge_inferred":      "推断",
	"cite_moved":          " — 已从第 {n} 行改正",
	"open":                "打开 ↗",
	"not_verified":        "未验证：{why}",
	"meta_commit":         "提交于 {date}",
	"meta_mapped":         "生成于 {date}",
	"meta_dirty":          "工作区有未提交的改动",
	"lang_other":          "其他",
	"stat_code":           "代码行",
	"stat_files":          "源文件",
	"stat_modules":        "模块",
	"stat_commits":        "提交",
	"stat_commits_recent": "提交（近期）",
	"stat_authors":        "位作者，近 {d} 天",
	"stat_tests":          "测试代码行",
	"h_what":              "这是什么",
	"no_summary":          "还没有写概述。",
	"h_run":               "怎么跑",
	"h_ship":              "怎么发布",
	"h_arch":              "架构",
	"arch_lede":           "方块是模块，大小按代码行数。箭头是模块之间真实的引用：导入，以及 Rust 里一个文件用到另一个文件的类型。分层和名字是读代码得来的。点一个方块看看。",
	"panel_empty":         "点一个模块，看它做什么、有哪些关键文件、谁在用它。",
	"box_n":               "{lines} 行 · {files} 个文件",
	"key_in":              "用到所选模块",
	"key_out":             "被所选模块用到",
	"key_edge":            "其他引用（宽屏）",
	"none":                "无。",
	"more":                "…还有 {n} 个",
	"close":               "关闭",
	"kv_code":             "代码行",
	"kv_files":            "文件",
	"kv_tests":            "测试行",
	"kv_commits":          "提交",
	"kv_commits_w":        "近 {d} 天提交",
	"kv_recent":           "近 30 天",
	"kv_last":             "最近改动",
	"folds":               "合并了这些小目录",
	"key_files":           "关键文件",
	"used_by":             "被谁用（{n}）",
	"uses":                "用到谁（{n}）",
	"largest":             "最大的文件",
	"who_works":           "谁在这里改",
	"h_flows":             "关键流程",
	"flows_lede":          "一步一步看会发生什么，每一步都标了代码位置。点位置可以看那几行。",
	"no_flows":            "还没有写流程。",
	"h_change":            "哪里常改",
	"change_lede":         "来自 git 历史：地图所在提交之前的 {d} 天，共 {n} 个提交。",
	"no_git":              "不是 git 仓库，没有历史。",
	"h_hot":               "热点：改得多，文件也大",
	"hot_n":               "{c} 次提交 · {l} 行",
	"h_busy":              "最活跃的模块（全部 / 近 30 天）",
	"h_recent":            "最近动态",
	"people_note":         "统计窗口内的提交数。想看某个模块：到「架构」里点它的方块。",
	"h_start":             "从哪读起",
	"start_lede":          "按顺序读这些文件。",
	"no_start":            "还没有写阅读清单。",
	"h_gloss":             "术语表",
	"foot_observed":       "实测",
	"foot_obs_1":          "的内容（大小、箭头、历史）来自 ",
	"foot_obs_2":          "，对应提交 {c}。",
	"this_tree":           "当前工作区",
	"foot_inferred":       "推断",
	"foot_inf":            "的文字（名字、分层、流程、解释）由智能体读代码写成；它引用的每个位置都对照代码检查过。",
	"foot_checks":         "共检查 {total} 处引用：{ok} 处准确，{moved} 处已改到符号所在的行，{unchecked} 处没有符号可查，{broken} 处失效。",
	"foot_imports":        "导入：{r} 个已解析，{u} 个未解析。{methods}",
}

func chromeLabel(table map[string]string, key, english string) string {
	if v, ok := table[key]; ok {
		return v
	}
	return english
}
