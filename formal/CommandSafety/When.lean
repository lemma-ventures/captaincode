import CommandSafety.Execution

namespace CommandSafety.When

inductive Observation where
  | absent
  | matched
  | failed
  | cancelled
  deriving DecidableEq

structure Result where
  checks : Nat
  starts : Nat

def poll (observe : Nat → Observation) : Nat → Result
  | 0 => ⟨0, 0⟩
  | n + 1 =>
    match observe n with
    | .absent =>
      let rest := poll observe n
      ⟨rest.checks + 1, rest.starts⟩
    | .matched => ⟨1, 1⟩
    | .failed => ⟨1, 0⟩
    | .cancelled => ⟨0, 0⟩

def run (typed : Bool) (observe : Nat → Observation) (fuel : Nat) : Result :=
  if typed then poll observe fuel else ⟨0, 0⟩

theorem poll_bounded (observe : Nat → Observation) (fuel : Nat) :
    (poll observe fuel).checks ≤ fuel ∧ (poll observe fuel).starts ≤ 1 := by
  induction fuel with
  | zero => simp [poll]
  | succ n ih =>
    simp only [poll]
    split <;> simp_all <;> omega

theorem run_bounded (typed : Bool) (observe : Nat → Observation) (fuel : Nat) :
    (run typed observe fuel).checks ≤ fuel ∧ (run typed observe fuel).starts ≤ 1 := by
  cases typed <;> simp [run, poll_bounded]

theorem untyped_never_starts (observe : Nat → Observation) (fuel : Nat) :
    (run false observe fuel).starts = 0 := by simp [run]

theorem needs_match (observe : Nat → Observation) (fuel : Nat)
    (h : (poll observe fuel).starts = 1) :
    ∃ n, n < fuel ∧ observe n = .matched := by
  induction fuel with
  | zero => simp [poll] at h
  | succ n ih =>
    simp only [poll] at h
    split at h
    · obtain ⟨k, hk, hm⟩ := ih h
      exact ⟨k, Nat.lt_trans hk (Nat.lt_succ_self n), hm⟩
    · exact ⟨n, Nat.lt_succ_self n, by assumption⟩
    · contradiction
    · contradiction

theorem cancelled_never_starts (fuel : Nat) :
    (poll (fun _ => .cancelled) fuel).starts = 0 := by
  cases fuel <;> simp [poll]

theorem failed_never_starts (fuel : Nat) :
    (poll (fun _ => .failed) fuel).starts = 0 := by
  cases fuel <;> simp [poll]

def actionTurns (typed : Bool) (observe : Nat → Observation) (fuel : Nat)
    (ok : Nat → Bool) (action : Prog) (budget : Nat) : Nat :=
  (run typed observe fuel).starts * (runP ok action budget).turns

theorem action_budget (typed : Bool) (observe : Nat → Observation) (fuel : Nat)
    (ok : Nat → Bool) (action : Prog) (budget : Nat) :
    actionTurns typed observe fuel ok action budget ≤ budget := by
  have hs := (run_bounded typed observe fuel).2
  have ht := runP_turns_le ok action budget
  unfold actionTurns
  exact Nat.le_trans (Nat.mul_le_mul_right _ hs) (by simpa using ht)

end CommandSafety.When
