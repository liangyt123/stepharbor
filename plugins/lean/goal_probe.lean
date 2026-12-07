-- Trusted probe. Never executes model-authored syntax.
open Lean Meta Elab Tactic in
elab "stepharbor_capture_goal" : tactic => do
  let [goal] ← getUnsolvedGoals | throwError "expected exactly one goal"
  goal.withContext do
    let mut locals : Array Expr := #[]
    for decl in ← getLCtx do
      -- Lean introduces an auxiliary self-reference for the theorem under elaboration.
      -- Do not abstract it: reject any surviving free-variable dependency below.
      unless decl.isAuxDecl do
        locals := locals.push decl.toExpr
    if locals.size > 16 then
      throwError "local context limit"
    let target ← instantiateMVars (← goal.getType)
    let closed ← instantiateMVars (← mkForallFVars locals target (generalizeNondepLet := false))
    if closed.hasFVar || closed.hasMVar || closed.hasLooseBVars then
      throwError "goal is not closed"
    unless ← isProp closed do
      throwError "expected proposition"
    let rendered := (← ppExpr closed).pretty
    let payload := Json.mkObj [("Statement", toJson rendered), ("LocalCount", toJson locals.size)]
    logInfo m!"STEPHARBOR_GOAL {payload.compress}"
