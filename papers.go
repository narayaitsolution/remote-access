package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Paper struct {
	Title    string   `json:"title"`
	Authors  []string `json:"authors"`
	Year     int      `json:"year"`
	Venue    string   `json:"venue"`
	DOI      string   `json:"doi"`
	URL      string   `json:"url"`
	Type     string   `json:"type"`
	CitedBy  int      `json:"citedBy"`
	Abstract string   `json:"abstract"`
	Bibtex   string   `json:"bibtex"`
}

type openAlexWork struct {
	Title       string           `json:"display_name"`
	DOI         string           `json:"doi"`
	Year        int              `json:"publication_year"`
	Type        string           `json:"type"`
	CitedBy     int              `json:"cited_by_count"`
	Retracted   bool             `json:"is_retracted"`
	Abstract    map[string][]int `json:"abstract_inverted_index"`
	Authorships []struct {
		Author struct {
			Name string `json:"display_name"`
		} `json:"author"`
	} `json:"authorships"`
	Location struct {
		URL    string `json:"landing_page_url"`
		Source struct {
			Name string `json:"display_name"`
		} `json:"source"`
	} `json:"primary_location"`
}

type crossrefWork struct {
	Title     []string `json:"title"`
	Venue     []string `json:"container-title"`
	DOI       string   `json:"DOI"`
	URL       string   `json:"URL"`
	Type      string   `json:"type"`
	Abstract  string   `json:"abstract"`
	CitedBy   int      `json:"is-referenced-by-count"`
	Published struct {
		Parts [][]int `json:"date-parts"`
	} `json:"published"`
	Author    []struct{ Given, Family, Name string } `json:"author"`
	Updates   []struct{ Type string }                `json:"update-to"`
	UpdatedBy []struct{ Type string }                `json:"updated-by"`
	Retracted bool                                   `json:"is-retracted"`
}

var paperPrivateQuery = regexp.MustCompile(`(?i)(?:\b[A-Z]:[/\\]|\\\\|(?:^|\s)[.~]?[/\\]|\.(?:tex|ltx|bib|pdf|sty|cls)(?:\s|$))`)

func (a *App) SearchPapers(query string, limit int) ([]Paper, error) {
	query = strings.TrimSpace(query)
	if query == "" || utf8.RuneCountInString(query) > 300 || limit < 1 || limit > 20 {
		return nil, errors.New(L("kueri atau batas pencarian tidak valid", "invalid search query or limit"))
	}
	if strings.Contains(query, "@") || paperPrivateQuery.MatchString(query) {
		return nil, errors.New(L("jangan masukkan alamat email atau nama berkas dalam pencarian", "do not include email addresses or file names in searches"))
	}
	papers, err := searchOpenAlex(query, limit)
	if err == nil {
		return papers, nil
	}
	return searchCrossref(query, limit)
}

func paperRequest(host, endpoint string, params url.Values, result any) error {
	address := url.URL{Scheme: "https", Host: host, Path: endpoint, RawQuery: params.Encode()}
	request, err := http.NewRequest(http.MethodGet, address.String(), nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", "RemoteTerminal/"+appVersion)
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || req.URL.Host != host || req.URL.User != nil || len(via) >= 4 {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		return errors.New(L("layanan pencarian tidak dapat dijangkau", "paper search service is unreachable"))
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf(L("pencarian gagal (HTTP %d)", "paper search failed (HTTP %d)"), response.StatusCode)
	}
	const limit = 5 * 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return errors.New(L("respons pencarian terlalu besar", "paper search response is too large"))
	}
	if err := json.Unmarshal(data, result); err != nil {
		return errors.New(L("respons pencarian tidak valid", "invalid paper search response"))
	}
	return nil
}

func searchOpenAlex(query string, limit int) ([]Paper, error) {
	var response struct{ Results []openAlexWork }
	params := url.Values{"search": {query}, "per-page": {strconv.Itoa(limit)}}
	if err := paperRequest("api.openalex.org", "/works", params, &response); err != nil {
		return nil, err
	}
	papers := []Paper{}
	for _, work := range response.Results {
		paper := Paper{Title: work.Title, Authors: []string{}, Year: work.Year, Venue: work.Location.Source.Name, DOI: work.DOI, URL: work.Location.URL, Type: work.Type, CitedBy: work.CitedBy, Abstract: openAlexAbstract(work.Abstract)}
		for _, author := range work.Authorships {
			paper.Authors = append(paper.Authors, author.Author.Name)
		}
		if finalizePaper(&paper, work.Retracted) {
			papers = append(papers, paper)
		}
		if len(papers) == limit {
			break
		}
	}
	return papers, nil
}

func searchCrossref(query string, limit int) ([]Paper, error) {
	var response struct {
		Message struct{ Items []crossrefWork }
	}
	params := url.Values{"query": {query}, "rows": {strconv.Itoa(limit)}}
	if err := paperRequest("api.crossref.org", "/works", params, &response); err != nil {
		return nil, err
	}
	papers := []Paper{}
	for _, work := range response.Message.Items {
		paper := Paper{Authors: []string{}, DOI: work.DOI, URL: work.URL, Type: work.Type, CitedBy: work.CitedBy, Abstract: work.Abstract}
		if len(work.Title) > 0 {
			paper.Title = work.Title[0]
		}
		if len(work.Venue) > 0 {
			paper.Venue = work.Venue[0]
		}
		if len(work.Published.Parts) > 0 && len(work.Published.Parts[0]) > 0 {
			paper.Year = work.Published.Parts[0][0]
		}
		for _, author := range work.Author {
			name := strings.TrimSpace(author.Given + " " + author.Family)
			if name == "" {
				name = author.Name
			}
			paper.Authors = append(paper.Authors, name)
		}
		retracted := work.Retracted
		for _, update := range append(work.Updates, work.UpdatedBy...) {
			if update.Type == "retraction" {
				retracted = true
			}
		}
		if finalizePaper(&paper, retracted) {
			papers = append(papers, paper)
		}
		if len(papers) == limit {
			break
		}
	}
	return papers, nil
}

func openAlexAbstract(index map[string][]int) string {
	words := make([]string, 1500)
	for word, positions := range index {
		for _, pos := range positions {
			if pos >= 0 && pos < len(words) && (words[pos] == "" || word < words[pos]) {
				words[pos] = word
			}
		}
	}
	var result strings.Builder
	for _, word := range words {
		if word == "" {
			continue
		}
		result.WriteString(word)
		result.WriteByte(' ')
		if result.Len() >= 6000 {
			break
		}
	}
	return result.String()
}

var paperTags = regexp.MustCompile(`<[^>]*>`)
var paperDOI = regexp.MustCompile(`^10\.\d{4,9}/[^\s]+$`)

func paperText(value string) string {
	return strings.Join(strings.Fields(paperTags.ReplaceAllString(html.UnescapeString(value), " ")), " ")
}

func finalizePaper(paper *Paper, retracted bool) bool {
	paper.DOI = strings.TrimPrefix(strings.TrimPrefix(paper.DOI, "https://doi.org/"), "http://doi.org/")
	if !paperDOI.MatchString(paper.DOI) {
		paper.DOI = ""
	}
	landing, err := url.Parse(paper.URL)
	if err != nil || landing.Hostname() == "" || landing.Scheme != "https" && landing.Scheme != "http" || landing.User != nil {
		paper.URL = ""
	}
	if paper.URL == "" && paper.DOI != "" {
		paper.URL = (&url.URL{Scheme: "https", Host: "doi.org", Path: "/" + paper.DOI}).String()
	}
	if paper.URL == "" {
		return false
	}
	paper.Title = paperText(paper.Title)
	if retracted && !strings.HasPrefix(paper.Title, "[RETRACTED]") {
		paper.Title = "[RETRACTED] " + paper.Title
	}
	paper.Venue = paperText(paper.Venue)
	for i, author := range paper.Authors {
		paper.Authors[i] = paperText(author)
	}
	abstract := []rune(paperText(paper.Abstract))
	paper.Abstract = string(abstract[:min(len(abstract), 1500)])
	paper.Bibtex = paperBibtex(*paper)
	return true
}

func bibKeyPart(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, value)
}

var bibEscaper = strings.NewReplacer("\\", `\textbackslash{}`, "{", `\{`, "}", `\}`, "%", `\%`, "&", `\&`, "#", `\#`, "_", `\_`, "$", `\$`, "^", `\textasciicircum{}`, "~", `\textasciitilde{}`)

func paperBibtex(p Paper) string {
	author := "unknown"
	if len(p.Authors) > 0 {
		words := strings.Fields(p.Authors[0])
		if len(words) > 0 {
			author = bibKeyPart(words[len(words)-1])
		}
	}
	word := "paper"
	for _, candidate := range strings.Fields(strings.TrimPrefix(p.Title, "[RETRACTED]")) {
		if len(bibKeyPart(candidate)) > 2 {
			word = bibKeyPart(candidate)
			break
		}
	}
	kind, venueField := "misc", "howpublished"
	journalTypes := []string{"article", "journal-article", "review", "letter", "editorial"}
	if slices.Contains(journalTypes, p.Type) {
		kind, venueField = "article", "journal"
	}
	fields := [][2]string{{"title", p.Title}, {"author", strings.Join(p.Authors, " and ")}, {"year", strconv.Itoa(p.Year)}, {venueField, p.Venue}, {"doi", p.DOI}, {"url", p.URL}}
	var result strings.Builder
	fmt.Fprintf(&result, "@%s{%s%d%s,\n", kind, author, p.Year, word)
	for _, field := range fields {
		if field[1] != "" {
			fmt.Fprintf(&result, "  %s = {%s},\n", field[0], bibEscaper.Replace(field[1]))
		}
	}
	result.WriteString("}")
	return result.String()
}
