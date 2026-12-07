-- Experimental, advisory only. The caller must isolate this entire process.
-- User text is parsed as a single term, not interpolated into a command.
import Mathlib
import Lean.Util.CollectAxioms
import Lean.Util.Sorry

set_option autoImplicit false
set_option maxHeartbeats 200000
set_option maxRecDepth 512

open Lean Meta Elab Command in
elab "stepharbor_native_probe " input:str : command => do
  liftTermElabM do
    let stx ← match Parser.runParserCategory (← getEnv) `term input.getString with
      | .ok stx => pure stx
      | .error msg => throwError "invalid proposition syntax: {msg}"
    let expr ← Term.withoutErrToSorry do
      let expr ← Term.elabTermEnsuringType stx (some (mkSort Level.zero))
      Term.synthesizeSyntheticMVarsNoPostponing
      instantiateMVars expr
    if expr.hasMVar || expr.hasFVar || expr.hasLooseBVars || expr.hasSorry then
      throwError "expected a closed proposition"
    let rendered := (← ppExpr expr).pretty
    let payload := Json.mkObj [("Statement", toJson rendered)]
    logInfo m!"STEPHARBOR_NATIVE {payload.compress}"

-- Experimental proof generation and independent term replay. Both
-- executions must be isolated. No production proof receipt is issued.
open Lean Meta Elab Command in
elab "stepharbor_native_check " input:str polarity:str mode:str data:str : command => do
  liftTermElabM do
    let parseTerm (value : String) (expected : Expr) : TermElabM Expr := do
      let stx ← match Parser.runParserCategory (← getEnv) `term value with
        | .ok stx => pure stx
        | .error msg => throwError "invalid native term: {msg}"
      let e ← Term.withoutErrToSorry do
        let e ← Term.elabTermEnsuringType stx (some expected)
        Term.synthesizeSyntheticMVarsNoPostponing
        instantiateMVars e
      if e.hasMVar || e.hasFVar || e.hasLooseBVars || e.hasSorry then
        throwError "expected a closed term without sorry"
      return e
    let proposition ← parseTerm input.getString (mkSort Level.zero)
    let target ← match polarity.getString with
      | "prove" => pure proposition
      | "refute" => pure (mkApp (mkConst ``Not) proposition)
      | _ => throwError "unknown polarity"
    let proof ← if mode.getString == "replay" then
      parseTerm data.getString target
    else if mode.getString == "search" then
      let recipe ← match data.getString with
        | "simp" => pure "by intros; simp"
        | "omega" => pure "by intros; omega"
        | "aesop" => pure "by intros; aesop"
        | "decide" => pure "by decide"
        | "exact" => pure "by intros; exact?"
        | _ => throwError "unknown search recipe"
      parseTerm recipe target
    else
      throwError "unknown proof mode"
    let name := `stepharbor_native_checked
    addDecl (.thmDecl { name := name, levelParams := [], type := target, value := proof })
    let axioms ← collectAxioms name
    for ax in axioms do
      unless ax == `propext || ax == `Classical.choice || ax == `Quot.sound do
        throwError "unapproved axiom: {ax}"
    let render (e : Expr) : MetaM String :=
      withOptions (fun o => o.setBool `pp.all true) do
        return (← ppExpr e).pretty
    let statement ← render target
    let proofText ← render proof
    let payload := Json.mkObj [("Statement", toJson statement),
      ("Proof", toJson proofText), ("Axioms", toJson (axioms.map Name.toString))]
    logInfo m!"STEPHARBOR_NATIVE_CHECK {payload.compress}"
