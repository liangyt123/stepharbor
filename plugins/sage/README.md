# SageMath (bounded exact computation)

Install SageMath separately (Linux/WSL recommended) and make sage available
on PATH. Open checks the installed version and identifies the trusted
embedded worker. Run accepts typed bounded integer arguments, not code.
The worker uses Sage APIs and independently recomputes the result with
ordinary Python integer arithmetic before returning it. The same independent
checker can revalidate persisted receipts without Sage installed.

- integer-factor [n]: prime factorization of n, 2..1000000.
- cyclic-action [n,k]: order of a unit multiplier and orbit-length histogram
  on Z/nZ, n<=4096. Each histogram row is [length, number of cycles].
- elliptic-double [p,a,b]: cardinality, doubling kernel and image sizes,
  and cycle histogram if doubling is bijective, on a nonsingular short
  Weierstrass curve over a small prime field 5<=p<=257. Odd order means
  inverse doubling exists uniquely; its cycle lengths are the same as the
  forward permutation. Even order has no global inverse.

These are finite computations, not general theorem proofs or novelty
assessments. The worker is fixed source, not a sandbox for arbitrary Python.
Execution is bounded to 30 seconds and 64 KiB per stream; the operator
must trust the installed Sage runtime. The DAG owns durable execution;
this pure computation needs no remote submission ledger or polling loop.

Real acceptance: STEPHARBOR_SAGE_REAL=1 go test -run TestRealSage -v ./plugins/sage.
Default unit tests use a protocol fixture, not Sage.
