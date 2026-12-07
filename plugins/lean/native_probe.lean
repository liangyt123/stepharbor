-- Experimental, advisory only. The caller must isolate this entire process.
-- User text is parsed as a single term, not interpolated into a command.
import Mathlib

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
    if expr.hasMVar || expr.hasFVar || expr.hasLooseBVars then
      throwError "expected a closed proposition"
    let rendered := (← ppExpr expr).pretty
    let payload := Json.mkObj [("Statement", toJson rendered)]
    logInfo m!"STEPHARBOR_NATIVE {payload.compress}"
