# SageMath (bounded exact computation)

Install SageMath separately (Linux/WSL recommended) and make sage available
on PATH. Open checks the installed version and identifies the trusted
embedded worker. Run accepts typed bounded integer arguments, not code.
The worker uses Sage APIs and independently recomputes the result with
ordinary Python integer arithmetic before returning it. The same independent
checker can revalidate persisted receipts without Sage installed.

The embedded catalog.json is the single directory for planner descriptions,
argument count/ranges, named mathematical constraints and output shapes.
Catalog() exposes it without starting Sage. Both Go admission and the Python
reference checker consume the same directory. The generic result object
contains only fields declared for the selected operation. New operations
require a trusted Sage implementation and an independent exact verifier,
plus catalog metadata and tests; they do not require application changes.

- integer-factor [n]: prime factorization of n, 2..1000000.
- cyclic-action [n,k]: order of a unit multiplier and orbit-length histogram
  on Z/nZ, n<=4096. Each histogram row is [length, number of cycles].
- elliptic-double [p,a,b]: cardinality, doubling kernel and image sizes,
  and cycle histogram if doubling is bijective, on a nonsingular short
  Weierstrass curve over a small prime field 5<=p<=257. Odd order means
  inverse doubling exists uniquely; its cycle lengths are the same as the
  forward permutation. Even order has no global inverse.

- elliptic-subgroup [p,a,b,u,v]: enumerate the cyclic subgroup generated
  by the affine point (u,v), excluding infinity from the returned Points
  (in scalar order); Size, Kernel, Image, Cycles and InverseScalar describe
  doubling. InverseScalar=0 and empty Cycles mean even order.
- elliptic-inverse-polynomial [p,a,b,u,v]: on a specified odd-order cyclic
  subgroup, interpolate F and G over F_p with inverse coordinates
  (F(x), y*G(x)) for each nonidentity point; infinity maps to itself.
  Ascending coefficient arrays are padded to SampleCount, the number of
  distinct affine x coordinates; even-order subgroups return empty arrays
  and zero InverseScalar/SampleCount. This is finite interpolation, not
  global rational parameterization or a generic efficient inverse.
- elliptic-division [p,a,b,m]: coefficients and distinct field roots of
  division polynomials for m=3,4,5 and m<p; for m=4 the normalization is
  psi4/(2y), omitting the 2-torsion factor. A field root need not lift to a
  rational point. Independent short Weierstrass identities verify the
  exact coefficients. See [Sage division_polynomial](https://doc.sagemath.org/html/en/reference/arithmetic_curves/sage/schemes/elliptic_curves/ell_generic.html#sage.schemes.elliptic_curves.ell_generic.EllipticCurve_generic.division_polynomial).
- elliptic-double-fiber [p,a,b,target_x]: eliminate the source y coordinate
  for finite doubles with the given target x. Returns the quartic
  coefficients in ascending order modulo p and roots that actually lift to
  rational points with finite doubles; rejects denominator zeros. This is
  a specific elimination identity, not a general Groebner basis solver.

All four operations above share the existing small prime-field bounds
5<=p<=257, canonical coefficients/coordinates and nonsingular curve
constraint. For example, use {"Operation":"elliptic-subgroup","Args":[7,0,3,1,2]}
through math-compute, or as a Compute input in a math-research node.
The changed embedded catalog/worker/evidence changes Sage deployment
identity: use new run IDs; existing persisted results are retained.

- linear-congruence [a,b,m]: complete solution residues in Z/mZ.
- polynomial-derivative [c0,...,cd]: exact integer derivative, degree <=8.
- polynomial-roots [p,c0,...,cd]: all distinct roots over prime field p<=257.
- matrix-det [n,entries...]: exact determinant, integer matrices 1..4.

These are finite computations, not general theorem proofs or novelty
assessments. The worker is fixed source, not a sandbox for arbitrary Python.
Execution is bounded to 30 seconds and 64 KiB per stream; the operator
must trust the installed Sage runtime. The DAG owns durable execution;
this pure computation needs no remote submission ledger or polling loop.

Real acceptance: STEPHARBOR_SAGE_REAL=1 go test -run TestRealSage -v ./plugins/sage.
Default unit tests use a protocol fixture, not Sage.
