package main

type Report struct {
 Model string
 Offline bool
 Feedback bool
 Rounds int
 Total RoundResult
 UniqueCandidates int
 History []RoundResult
 Evidence []EvidenceRecord
}

func summarize(s State, model string, offline, feedback bool) Report {
 r:=Report{Model:model,Offline:offline,Feedback:feedback,Rounds:s.Round,UniqueCandidates:len(s.Seen),History:s.History,Evidence:s.Evidence}
 for _, h:=range s.History {
  r.Total.Accepted+=h.Accepted
  r.Total.Rejected+=h.Rejected
  r.Total.Duplicates+=h.Duplicates
  r.Total.Invalid+=h.Invalid
 }
 return r
}
