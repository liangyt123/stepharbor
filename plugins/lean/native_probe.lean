-- Experimental, advisory only. Every execution must be isolated.
-- User text is parsed as a single term, not interpolated into a command.
import Mathlib
import Lean.Util.CollectAxioms
import Lean.Util.Sorry

set_option autoImplicit false
set_option maxHeartbeats 200000
set_option maxRecDepth 512

open Lean Meta Elab Command

private def nativeTerm (value : String) (expected : Expr) : TermElabM Expr := do
  let stx ← match Parser.runParserCategory (← getEnv) `term value with
    | .ok stx => pure stx
    | .error msg => throwError "invalid native term: {msg}"
  let e ← Term.withoutErrToSorry do
    let e ← Term.elabTermEnsuringType stx (some expected)
    Term.synthesizeSyntheticMVarsNoPostponing
    instantiateMVars e
  if e.hasMVar || e.hasFVar || e.hasLooseBVars || e.hasSorry || e.hasLevelParam then
    throwError "expected a closed term without sorry or free universe parameters"
  return e

elab "stepharbor_native_probe " input:str : command => do
  liftTermElabM do
    let expr ← nativeTerm input.getString (mkSort Level.zero)
    let rendered := (← ppExpr expr).pretty
    let payload := Json.mkObj [("Statement", toJson rendered)]
    logInfo m!"STEPHARBOR_NATIVE {payload.compress}"

-- Experimental proof generation and independent term replay. Both
-- executions must be isolated. No production proof receipt is issued.
elab "stepharbor_native_check " input:str polarity:str mode:str data:str : command => do
  liftTermElabM do
    -- Snapshot the imported environment BEFORE elaborating any input.
    -- Declarations introduced during elaboration cannot be used as proof
    -- dependencies: the final kernel check uses this initial environment.
    let baseEnv ← getEnv
    let proposition ← withEnv baseEnv <| nativeTerm input.getString (mkSort Level.zero)
    let target ← match polarity.getString with
      | "prove" => pure proposition
      | "refute" => pure (mkApp (mkConst ``Not) proposition)
      | _ => throwError "unknown polarity"
    let proof? ← withEnv baseEnv do
      if mode.getString == "replay" then
        return some (← nativeTerm data.getString target)
      else if mode.getString == "search" then
        let recipe ← match data.getString with
          | "simp" => pure "by intros; simp"
          | "omega" => pure "by intros; omega"
          | "aesop" => pure "by intros; aesop"
          | "decide" => pure "by decide"
          | "exact" => pure "by intros; exact?"
          | _ => throwError "unknown search recipe"
        -- Only ordinary failures of the fixed search recipe are inconclusive.
        -- Parsing the user's proposition, internal exceptions, kernel and
        -- replay failures remain errors; no proof evidence is emitted here.
        try
          return some (← nativeTerm recipe target)
        catch ex =>
          match ex with
          | .error .. => return none
          | _ => throw ex
      else
        throwError "unknown proof mode"
    let some proof := proof? | do
      let statement := (← ppExpr target).pretty
      let payload := Json.mkObj [("Statement", toJson statement), ("Status", toJson "unknown")]
      logInfo m!"STEPHARBOR_NATIVE_CHECK {payload.compress}"
      return
    let name := `stepharbor_native_checked
    let declaration := Declaration.thmDecl {
      name := name, levelParams := [], type := target, value := proof }
    -- Use the pinned Lean kernel's own declaration checking API. Do not
    -- replay arbitrary additional constants into the trusted environment.
    let checkedEnv ← match baseEnv.addDeclCore 200000 declaration none (doCheck := true) with
      | .ok env => pure env
      | .error _ => throwError "kernel rejected proof in original Mathlib environment"
    withEnv checkedEnv do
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
