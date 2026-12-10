# Evidence-driven iteration

Use this loop to improve a feature, fix a defect, simplify a design or change
an architecture. Scale it to the task. An obvious, isolated defect may need
one reproduction and one regression check. A cross-boundary change may need
separate experiments and representative workflows.

1. **Define success.** State the intended outcome and the contracts to preserve.
   Pick a check that distinguishes the current behavior from the desired one.
   Reproduce the issue through a real caller at the selected revision. For a
   new capability, use a concrete caller scenario as the baseline and show
   where today's path falls short.
2. **Trace the cause.** Follow the path from the caller through the handoffs
   relevant to the outcome. Identify who owns the decision, state or resource,
   including what happens on retry, cancellation or restart when applicable.
   If the evidence conflicts with the suspected cause, update the hypothesis.
3. **Try a change.** State what changes, what should improve and what check
   would disprove it. Start with the existing boundary or contract. Compare
   another design when the current boundary is part of the problem. When
   learning from another system, identify the mechanism and verify its
   assumptions against StepHarbor's callers, state and failure guarantees.
4. **Verify the result.** Run the same scenario against the change, then check
   the contracts affected by it. For competing designs, isolate each change
   so its effects are attributable. Verify compatible changes together and
   check a representative scenario outside the one used to select the design.
5. **Use what you learned.** Keep the candidate with demonstrated benefit and
   acceptable tradeoffs. Record meaningful failed attempts and their evidence
   in the existing issue, change notes or experiment report. Turn a concrete
   remaining problem into the next reproduction. Finish when the agreed
   outcome is verified and the relevant risks are resolved, or when a specific
   blocker or an agreed experiment limit prevents further work. Report residual
   issues with the evidence needed to resume.

| Goal | Evidence to compare |
| --- | --- |
| Correctness | Expected output or state transition, plus relevant edge cases and concurrency |
| Recovery | Fault and restart reproduction, durable state, duplicate handling and time to resume |
| Usability | A real caller can discover, configure and complete the workflow, including actionable errors |
| Maintainability | Actual caller migration, ownership and dependency changes, and preserved behavior after removing duplication |
| Performance | Matched measurements of the user-visible outcome and the operation that explains it. See [performance investigation](performance.md). |

Apply the owning repository's checks. For framework refactors, use the
[maintainer architecture gate](maintainer.md) and the
[development reference](development.md) for validation, capability harvest and
retirement. Routine application changes can use the Skill's consumer fast path.
