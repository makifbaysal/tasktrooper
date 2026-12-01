package audience

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// A job is a build, a script, a study or a report carried out by another
// process: the member's own computer, for a server that executes nothing. The
// server keeps the records and checks every result; RunJob is the other side.

type JobKind string

const (
	JobBuild  JobKind = "build"
	JobScript JobKind = "script"
	// JobStudy asks the people who have not answered yet and then writes the
	// report, unless HoldReport.
	JobStudy  JobKind = "study"
	JobReport JobKind = "report"
)

type Job struct {
	Kind JobKind `json:"kind"`
	// RefID is the audience of a build, and the study of everything else.
	RefID      uuid.UUID              `json:"ref_id"`
	Provider   domain.LLMProviderType `json:"provider"`
	Model      string                 `json:"model,omitempty"`
	Effort     string                 `json:"effort,omitempty"`
	PersonaIDs []uuid.UUID            `json:"persona_ids,omitempty"`
	HoldReport bool                   `json:"hold_report,omitempty"`
}

// JobHost hands jobs to another process.
type JobHost interface {
	// Take answers false for a job that has to run here.
	Take(ctx context.Context, job Job) bool
	// Holds says whether a job of id is out.
	Holds(ctx context.Context, id uuid.UUID) bool
	// Withdraw takes id's job back; false when there was none.
	Withdraw(ctx context.Context, id uuid.UUID) bool
}

// JobSnapshot is everything a job is carried out from. The two texts are
// beside the records because their own JSON leaves them out.
type JobSnapshot struct {
	Job             Job                  `json:"job"`
	Audience        domain.Audience      `json:"audience"`
	ProductContext  string               `json:"product_context,omitempty"`
	Study           *domain.Study        `json:"study,omitempty"`
	ProductSnapshot string               `json:"product_snapshot,omitempty"`
	Personas        []domain.Persona     `json:"personas,omitempty"`
	Answers         []domain.StudyAnswer `json:"answers,omitempty"`
}

// JobResult is how a job ended. Error is set when it failed.
type JobResult struct {
	Personas []domain.Persona    `json:"personas,omitempty"`
	Script   *domain.StudyScript `json:"script,omitempty"`
	Report   *domain.Report      `json:"report,omitempty"`
	Error    string              `json:"error,omitempty"`
}

// JobSink takes what a job produces on the way.
type JobSink interface {
	// Answer keeps one person's answer; the same one may be given again.
	Answer(ctx context.Context, a domain.StudyAnswer) error
	// Synthesizing says that the interviews are over and the report is next.
	Synthesizing(ctx context.Context) error
}

func (s *Service) holds(ctx context.Context, id uuid.UUID) bool {
	return s.d.Jobs != nil && s.d.Jobs.Holds(ctx, id)
}

// launch gives the job away, or runs work in the background of this process.
func (s *Service) launch(ctx context.Context, done func(), job Job, rt domain.Agent, work func()) {
	job.Provider, job.Model, job.Effort = rt.ProviderType, rt.Model, rt.Effort
	if s.d.Jobs != nil && s.d.Jobs.Take(ctx, job) {
		s.release(job.RefID)
		return
	}
	go func() {
		defer done()
		work()
	}()
}

func idsOf(personas []domain.Persona) []uuid.UUID {
	ids := make([]uuid.UUID, len(personas))
	for i, p := range personas {
		ids[i] = p.ID
	}
	return ids
}

// Snapshot is the job's records as they are now.
func (s *Service) Snapshot(ctx context.Context, job Job) (JobSnapshot, error) {
	snap := JobSnapshot{Job: job}
	audienceID := job.RefID
	if job.Kind != JobBuild {
		st, err := s.d.Store.GetStudy(ctx, job.RefID)
		if err != nil {
			return snap, err
		}
		st.Report = nil
		snap.Study, snap.ProductSnapshot, audienceID = &st, st.ProductSnapshot, st.AudienceID
	}
	a, err := s.d.Store.GetAudience(ctx, audienceID)
	if err != nil {
		return snap, err
	}
	snap.Audience, snap.ProductContext = a, a.ProductContext
	if job.Kind == JobStudy || job.Kind == JobReport {
		if snap.Answers, err = s.d.Store.ListAnswers(ctx, job.RefID); err != nil {
			return snap, err
		}
	}
	if job.Kind == JobStudy {
		all, err := s.d.Store.ListPersonas(ctx, audienceID)
		if err != nil {
			return snap, err
		}
		for _, p := range all {
			if slices.Contains(job.PersonaIDs, p.ID) {
				snap.Personas = append(snap.Personas, p)
			}
		}
	}
	return snap, nil
}

// jobStore is the part of the store an interview writes to.
type jobStore struct {
	port.AudienceStore
	sink JobSink
	keep func(domain.StudyAnswer)
	fail func(error)
}

func (j jobStore) SaveAnswer(ctx context.Context, a domain.StudyAnswer) error {
	if err := j.sink.Answer(ctx, a); err != nil {
		j.fail(err)
		return err
	}
	j.keep(a)
	return nil
}

func (jobStore) BumpStudyProgress(context.Context, uuid.UUID, int, int) (int, int, error) {
	return 0, 0, nil
}

// RunJob carries a job out. An error is a job that did not end: it was stopped,
// or what it produced could not be handed over. A job that failed answers a
// result that says so.
func RunJob(ctx context.Context, d Deps, snap JobSnapshot, sink JobSink) (res JobResult, err error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	defer func() {
		if r := recover(); r != nil {
			log.Error().Interface("panic", r).Str("ref_id", snap.Job.RefID.String()).Msg("audience: a job panicked")
			res, err = JobResult{Error: "The work crashed."}, nil
		}
	}()
	answers := slices.Clone(snap.Answers)
	kept := make(chan domain.StudyAnswer, len(snap.Personas))
	d.Store = jobStore{sink: sink, keep: func(a domain.StudyAnswer) { kept <- a }, fail: func(err error) { stop(err) }}
	d.Jobs = nil
	s := NewService(d)
	rt := domain.Agent{ProviderType: snap.Job.Provider, Model: snap.Job.Model, Effort: snap.Job.Effort}
	a := snap.Audience
	a.ProductContext = snap.ProductContext
	var st domain.Study
	if snap.Study != nil {
		st = *snap.Study
		st.ProductSnapshot = snap.ProductSnapshot
	} else if snap.Job.Kind != JobBuild {
		return JobResult{}, errors.New("the job names no study")
	}

	switch snap.Job.Kind {
	case JobBuild:
		personas, werr := s.writePersonas(ctx, a, rt)
		res.Personas = personas
		if werr != nil {
			res = JobResult{Error: clip(werr.Error(), 500)}
		}
	case JobScript:
		script, werr := s.writeScript(ctx, st, a, rt)
		res.Script = script
		if werr != nil {
			res = JobResult{Error: clip(werr.Error(), 300)}
		}
	case JobStudy, JobReport:
		answered := map[uuid.UUID]bool{}
		for _, ans := range answers {
			if ans.PersonaID != nil {
				answered[*ans.PersonaID] = true
			}
		}
		pending := slices.DeleteFunc(slices.Clone(snap.Personas), func(p domain.Persona) bool { return answered[p.ID] })
		if snap.Job.Kind == JobStudy {
			s.askAll(ctx, ctx, st, a, pending, rt)
			close(kept)
			for ans := range kept {
				answers = append(answers, ans)
			}
		}
		if ctx.Err() != nil || snap.Job.HoldReport {
			break
		}
		sortAnswers(answers)
		if len(okAnswers(answers)) == 0 {
			res.Error = noOneAnswered
			break
		}
		if serr := sink.Synthesizing(ctx); serr != nil {
			return JobResult{}, serr
		}
		report := s.synthesize(ctx, st, a, answers, rt)
		res.Report = &report
	default:
		return JobResult{}, fmt.Errorf("unknown job %q", snap.Job.Kind)
	}
	if ctx.Err() != nil {
		return JobResult{}, context.Cause(ctx)
	}
	return res, nil
}

// CheckAnswer is the answer as it may be kept: about a person the job asks, of
// a size and shape an interview has. The computer that sent it is not trusted.
func CheckAnswer(snap JobSnapshot, a domain.StudyAnswer) (domain.StudyAnswer, error) {
	if snap.Job.Kind != JobStudy || a.PersonaID == nil {
		return a, invalid("that is not an answer of this study")
	}
	i := slices.IndexFunc(snap.Personas, func(p domain.Persona) bool { return p.ID == *a.PersonaID })
	if i < 0 {
		return a, invalid("that person is not asked by this study")
	}
	out := domain.StudyAnswer{StudyID: snap.Job.RefID, PersonaID: a.PersonaID, Persona: snapshotOf(snap.Personas[i]), Status: "ok"}
	if a.Status != "ok" {
		out.Status, out.Error = "failed", clip(a.Error, 300)
		return out, nil
	}
	ans := a.Answers
	ans.IntentScore = clamp10(ans.IntentScore)
	if ans.Verdict = oneOf(ans.Verdict, "yes", "maybe", "no"); ans.Verdict == "" {
		ans.Verdict = verdictFromScore(ans.IntentScore)
	}
	ans.Reasoning, ans.Quote, ans.Stronger = clip(ans.Reasoning, 600), clip(ans.Quote, 300), clip(ans.Stronger, 300)
	ans.Missing, ans.Objections, ans.Alternatives = clipList(ans.Missing), clipList(ans.Objections), clipList(ans.Alternatives)
	ans.PriceReactions = head(ans.PriceReactions, maxPricePoints)
	for i := range ans.PriceReactions {
		ans.PriceReactions[i].Comment = clip(ans.PriceReactions[i].Comment, 300)
	}
	ans.Answers = head(ans.Answers, 60)
	for i := range ans.Answers {
		ans.Answers[i].Question, ans.Answers[i].Answer = clip(ans.Answers[i].Question, maxQuestionLen), clip(ans.Answers[i].Answer, 600)
	}
	st := *snap.Study
	switch st.Kind {
	case domain.KindLandingPageTest:
		if ans.Landing == nil {
			return a, invalid("the answer says nothing about the page")
		}
	case domain.KindMessageTesting:
		n := len(st.Inputs.Variants)
		if len(ans.Ratings) != n || ans.BestVariant < 1 || ans.BestVariant > n {
			return a, invalid("the answer does not rate every line")
		}
		for i := range ans.Ratings {
			r := &ans.Ratings[i]
			if r.Variant != i+1 {
				return a, invalid("the answer does not rate every line")
			}
			r.Clarity, r.Relevance, r.Credibility, r.Appeal = clamp10(r.Clarity), clamp10(r.Relevance), clamp10(r.Credibility), clamp10(r.Appeal)
			r.Comment = clip(r.Comment, 240)
		}
	case domain.KindABTest:
		if ans.PageA == nil || ans.PageB == nil || oneOf(ans.Preferred, "a", "b") == "" || oneOf(ans.ShownFirst, "a", "b") == "" {
			return a, invalid("the answer does not judge both pages")
		}
	}
	if l := ans.Landing; l != nil {
		l.ClarityScore, l.FirstImpression, l.Change, l.TrustSignals = clamp10(l.ClarityScore), clip(l.FirstImpression, 400), clip(l.Change, 300), clipList(l.TrustSignals)
	}
	for _, p := range []*domain.PageAssessment{ans.PageA, ans.PageB} {
		if p == nil {
			continue
		}
		p.ClarityScore, p.ActScore = clamp10(p.ClarityScore), clamp10(p.ActScore)
		if p.Verdict = oneOf(p.Verdict, "yes", "maybe", "no"); p.Verdict == "" {
			p.Verdict = verdictFromScore(p.ActScore)
		}
		p.FirstImpression, p.Change = clip(p.FirstImpression, 400), clip(p.Change, 300)
		p.Objections, p.Missing, p.TrustSignals = clipList(p.Objections), clipList(p.Missing), clipList(p.TrustSignals)
	}
	out.Answers = ans
	return out, nil
}

func head[T any](l []T, n int) []T { return l[:min(len(l), n)] }

func clipList(l []string) []string {
	l = head(l, 6)
	for i := range l {
		l[i] = clip(l[i], 160)
	}
	return l
}

// MarkSynthesizing says that the study's report is being written.
func (s *Service) MarkSynthesizing(ctx context.Context, id uuid.UUID) error {
	st, err := s.d.Store.GetStudy(ctx, id)
	if err != nil || st.Status != domain.StudyRunning {
		return err
	}
	st.Status = domain.StudySynthesizing
	return s.d.Store.SaveStudy(ctx, st)
}

// SettleJob records how a job ended. It may be called again with the same
// result, and answers an error when nothing was recorded.
func (s *Service) SettleJob(ctx context.Context, job Job, res JobResult) error {
	var failed error
	if res.Error != "" {
		failed = errors.New(clip(res.Error, 500))
	}
	if job.Kind == JobBuild {
		a, err := s.d.Store.GetAudience(ctx, job.RefID)
		if err != nil {
			return err
		}
		if a.Status != domain.AudienceBuilding {
			return nil
		}
		personas := checkPersonas(res.Personas, a.PersonaTarget)
		if failed == nil && len(personas) < (a.PersonaTarget+1)/2 {
			failed = fmt.Errorf("the model wrote only %d of %d people; try again", len(personas), a.PersonaTarget)
		}
		s.finishBuild(ctx, a, personas, failed)
		if a, err = s.d.Store.GetAudience(ctx, job.RefID); err != nil {
			return err
		}
		if a.Status == domain.AudienceBuilding {
			return errors.New("the built audience could not be recorded")
		}
		return nil
	}

	st, err := s.d.Store.GetStudy(ctx, job.RefID)
	if err != nil {
		return err
	}
	switch job.Kind {
	case JobScript:
		if failed == nil && res.Script == nil {
			failed = errors.New("no script was written")
		}
		return s.finishScript(ctx, st, res.Script, failed)
	case JobStudy, JobReport:
		if st.Status != domain.StudyRunning && st.Status != domain.StudySynthesizing {
			return nil
		}
		answers, err := s.d.Store.ListAnswers(ctx, st.ID)
		if err != nil {
			return err
		}
		sortAnswers(answers)
		if failed == nil && job.HoldReport {
			s.holdForReport(ctx, st.ID)
		} else {
			if failed == nil && len(okAnswers(answers)) == 0 {
				failed = errors.New(noOneAnswered)
			}
			if failed == nil && res.Report == nil {
				failed = errors.New("no report was written")
			}
			if failed != nil {
				s.finishStudy(ctx, st, nil, failed.Error())
			} else {
				report := s.checkReport(st, answers, *res.Report)
				s.finishStudy(ctx, st, &report, "")
			}
		}
		if st, err = s.d.Store.GetStudy(ctx, st.ID); err != nil {
			return err
		}
		if st.Status == domain.StudyRunning || st.Status == domain.StudySynthesizing {
			return errors.New("the study's outcome could not be recorded")
		}
		return nil
	}
	return fmt.Errorf("unknown job %q", job.Kind)
}

// checkPersonas reads sent people as a model's answer is read.
func checkPersonas(sent []domain.Persona, target int) []domain.Persona {
	people := make([]map[string]any, 0, len(sent))
	for _, p := range head(sent, target) {
		people = append(people, map[string]any{"name": p.Name, "segment": p.Segment, "age": p.Age, "role": p.Role, "location": p.Location,
			"bio": p.Bio, "goals": p.Goals, "pains": p.Pains, "current_solution": p.CurrentSolution, "budget": p.Budget,
			"tech_savviness": p.TechSavviness, "personality": p.Personality, "quote": p.Quote})
	}
	raw, err := jsonText(map[string]any{"personas": people})
	if err != nil {
		return nil
	}
	out, err := parsePersonas(raw)
	if err != nil {
		return nil
	}
	return out
}

const (
	maxThemes = 20
	maxQuotes = 40
)

// checkReport keeps a sent report's words, within bounds, over numbers computed
// here from the answers.
func (s *Service) checkReport(st domain.Study, answers []domain.StudyAnswer, sent domain.Report) domain.Report {
	out := computeReport(st, answers)
	out.GeneratedAt = s.d.Now()
	ok := okAnswers(answers)
	names := map[string]bool{}
	for _, a := range ok {
		names[a.Persona.Name] = true
	}
	themes := func(l []domain.Theme) []domain.Theme {
		kept := []domain.Theme{}
		for _, t := range head(l, maxThemes) {
			var who []string
			for _, n := range t.Personas {
				if names[n] && !slices.Contains(who, n) {
					who = append(who, n)
				}
			}
			kept = append(kept, domain.Theme{Label: clip(t.Label, 160), Count: len(who), Pct: pct(len(who), len(ok)), Personas: who})
		}
		return kept
	}
	quotes := func(l []domain.ReportQuote) []domain.ReportQuote {
		kept := []domain.ReportQuote{}
		for _, q := range head(l, maxQuotes) {
			if !names[q.Persona] {
				continue
			}
			kept = append(kept, domain.ReportQuote{Version: oneOfUpper(q.Version), Persona: q.Persona, Segment: clip(q.Segment, 100), Role: clip(q.Role, 120),
				Text: clip(q.Text, 400), Topic: clip(q.Topic, 80), Sentiment: oneOf(q.Sentiment, "positive", "negative", "neutral")})
		}
		return kept
	}
	out.Summary, out.Verdict.Rationale = clip(sent.Summary, 1800), clip(sent.Verdict.Rationale, 600)
	for i := range out.Segments {
		for _, seg := range sent.Segments {
			if seg.Name == out.Segments[i].Name {
				out.Segments[i].Insight = clip(seg.Insight, 600)
				break
			}
		}
	}
	out.Objections, out.Needs, out.Alternatives, out.Quotes = themes(sent.Objections), themes(sent.Needs), themes(sent.Alternatives), quotes(sent.Quotes)
	if len(sent.Strengths) > 0 {
		out.Strengths = themes(sent.Strengths)
	}
	for _, r := range head(sent.Recommendations, maxThemes) {
		out.Recommendations = append(out.Recommendations, domain.Recommendation{Title: clip(r.Title, 160), Detail: clip(r.Detail, 600), Priority: oneOf(r.Priority, "high", "medium", "low")})
	}
	for _, q := range head(sent.OpenQuestions, 60) {
		out.OpenQuestions = append(out.OpenQuestions, domain.OpenQuestionDigest{Question: clip(q.Question, maxQuestionLen), Digest: clip(q.Digest, 800)})
	}
	if out.AB != nil && sent.AB != nil {
		for i := range out.AB.Sides {
			if len(sent.AB.Sides[i].Reasons) > 0 {
				out.AB.Sides[i].Reasons = themes(sent.AB.Sides[i].Reasons)
			}
			out.AB.Sides[i].Quotes = head(quotes(sent.AB.Sides[i].Quotes), 4)
		}
	}
	out.SynthesisFailed = sent.SynthesisFailed
	s.sign(&out, st, len(ok), len(answers))
	return out
}

func oneOfUpper(v string) string {
	switch v {
	case "A", "B":
		return v
	}
	return ""
}
