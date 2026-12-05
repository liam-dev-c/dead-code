# deadcode

A command-line tool that finds unreachable classes, methods, fields and
properties in Java and Kotlin repositories. It has built-in knowledge of
Spring, Lombok, JPA, Jackson, JUnit/TestNG, JAX-RS/CDI, Gradle and Kotlin
conventions.

```
$ deadcode .
src/main/java/com/example/service/UserService.java:21:19: unreachable field: UserService.clock (injected by @Autowired but never used)
src/main/java/com/example/service/UserService.java:28:17: unreachable method: UserService.unusedPublic
src/main/java/com/example/service/LegacyFormatter.java:3:7: unreachable class: LegacyFormatter
src/main/kotlin/com/example/kt/Greeting.kt:28:9: unreachable method: Registry.unused
```

## What it is based on

- **Go's `deadcode` command**
  ([blog post](https://go.dev/blog/deadcode),
  [source](https://pkg.go.dev/golang.org/x/tools/cmd/deadcode)). The overall
  model and the CLI come from it: compute what is *reachable from the
  program's roots* instead of asking "is this name used anywhere?", and report
  the rest. Code that is used only by other dead code is therefore dead too.
  The flags `-test`, `-filter`, `-whylive`, `-json`, `-f` and `-generated`
  behave like their Go counterparts.
- **Rapid Type Analysis (RTA)** (Bacon & Sweeney, *Fast Static Analysis of C++
  Virtual Function Calls*, OOPSLA 1996), which Go's tool also uses. A call
  can only dispatch to methods of types that are actually live. This tool has
  no type checker, so it approximates RTA by name. A use of `foo` reaches every
  member named `foo` whose owning type is live, and a live method reaches its
  overrides in live subtypes.
- **[tree-sitter](https://tree-sitter.github.io/)** grammars for Java and
  Kotlin, via [go-tree-sitter](https://github.com/smacker/go-tree-sitter). Only
  the source is parsed, so no build, classpath or compiler is needed.

## Install

Requires Go 1.27.4+ and a C compiler (tree-sitter is linked through cgo).

```
go install github.com/liam-dev-c/dead-code/cmd/deadcode@latest
# or, from a checkout:
go build -o deadcode ./cmd/deadcode
```

## Usage

```
deadcode [flags] [dir]
```

`dir` defaults to the current directory, and the whole tree below it is
analysed as one program. Point it at the repository root of a multi-module
build.

| Flag | Default | Meaning |
|------|---------|---------|
| `-test` | off | Include test source sets. Tests become roots and dead test code is reported. Without it, code used *only* by tests is reported as dead. |
| `-library` | off | Treat the public API as roots: Java `public`/`protected` and Kotlin non-`private`, non-`internal` declarations, outside tests. Use this for libraries. |
| `-confidence` | `high` | Minimum confidence to report: `high`, `medium` or `low` (see [Confidence](#confidence)). |
| `-filter re` | | Report only declarations whose fully-qualified name matches the regular expression. |
| `-whylive name` | | Print the chain from a root to a declaration instead of reporting. `name` may be a FQN (`com.x.Foo.bar`), a suffix (`Foo.bar`) or a simple name (`bar`). |
| `-json` | off | JSON output (schema below). |
| `-f template` | | Format each package record with a Go [`text/template`](https://pkg.go.dev/text/template). |
| `-generated` | off | Also report dead code in generated files. |
| `-keep re` | | Treat declarations whose FQN matches as roots. |
| `-keep-annotation A,B` | | Treat declarations with these annotations (simple names) as roots. |
| `-fail` | off | Exit with status 1 if anything is reported, for CI. |

Exit status is 0 on success, 1 with `-fail` and findings, and 2 on errors.

### Output

Text output has one line per finding, grouped by package:

```
<file>:<line>:<col>: unreachable <kind>: <Name> [<confidence>] (<note>)
```

The confidence is shown only when it is not `high`. The note is shown when
there is one, e.g. `injected via constructor but never used` or `reachable
only from AuditService.hook`. Members of a dead class are not listed
separately: the class finding covers them.

`-json` prints an array of package records. `-f` executes its template once
per record with the same fields:

```json
[
  {
    "Name": "com.example.service",
    "Decls": [
      {
        "Name": "UserService.unusedPublic",
        "FQN": "com.example.service.UserService.unusedPublic",
        "Kind": "method",
        "Lang": "java",
        "Position": { "File": "src/main/java/com/example/service/UserService.java", "Line": 28, "Col": 17 },
        "Confidence": "high",
        "Note": "",
        "Generated": false,
        "Test": false
      }
    ]
  }
]
```

`Kind` is one of `class`, `interface`, `enum`, `annotation`, `record`,
`object`, `method`, `function` (Kotlin top-level), `field` (Java) or
`property` (Kotlin). Example: `deadcode -f '{{range .Decls}}{{.FQN}}{{"\n"}}{{end}}' .`

### Explaining a result

`-whylive` prints the chain of reasons from a root to a live declaration:

```
$ deadcode -whylive UserDto.email .
root     method com.example.web.UserController.get  src/.../UserController.java:17  [@GetMapping]
 ref --> method com.example.service.UserService.find  src/.../UserService.java:23
 ref --> method com.example.mapper.UserMapper.toDto  src/.../UserMapper.java:7
 ref --> field com.example.dto.UserDto.email  src/.../UserDto.java:10
```

Each step is labelled with how it was reached:

| Label | Meaning |
|-------|---------|
| `root` | An entry point. |
| `resource` | Named in a resource file. |
| `ref` | Used by name. |
| `string` | Named in a string literal. |
| `member` | Owner of a live member. |
| `override` | Dispatched to (overrides a live or library method, or is an `operator`). |
| `bound` | Used by a framework once its class is live (JPA field, `@JsonProperty`, ...). |

## How it works

### 1. Discovery

- `.java`, `.kt` and `.aj` files are parsed. AspectJ files are parsed
  approximately with the Java grammar and everything in them is a root,
  because aspects are woven in rather than called.
- **Production code** is only the `main` and `generated` source sets of the
  Maven/Gradle layout (`src/main/java`, `src/generated/kotlin`, ...).
  Everything else counts as test code and is skipped unless `-test` is given:
  - any other source set: `test`, `integrationTest`, `testFixtures`, `jmh`,
    `docs`, ...;
  - any directory above `src/` whose name contains the word `test`, `tests`,
    `testing`, `integration`, `it`, `e2e` or `fixtures`, e.g.
    `integration-tests/`, `test-utils/`, `e2eTests/`. Names are split on
    punctuation and camelCase, so `latest/` and `contest/` are production.

  Directories below a source set are packages and never count: `test` in
  `org.springframework.test` is production. Outside the Maven/Gradle layout,
  any directory with a test word counts, which also catches generated test
  sources such as `build/generated/.../test`.
- **Build output** (`build/`, `target/` outside `src/`) is skipped, except
  `build/generated*` and `target/generated-sources`. Those are read because
  annotation processors (MapStruct, Dagger, ...) generate code that calls user
  code. Run your build first so they exist.
- **Generated files** are analysed but not reported (unless `-generated`).
  A file is generated if it is in `src/generated` or build output, or if its first 4 KB
  contain `@Generated`, `DO NOT EDIT`, `Code generated` or
  `Automatically generated`.
- **Resource files** (`.xml .yml .yaml .properties .factories .imports .conf
  .json .kts .gradle .groovy .ftl .html .jsp .vm .graphqls .sql`,
  `META-INF/services/*`) are scanned for dotted names. Any name that equals
  a class FQN makes that class a root. So does `pkg.FileKt.fn` for a Kotlin
  top-level function, or `pkg.Type.member` for a member.

### 2. What is reported

Classes, interfaces, enums, records, annotation types, Kotlin objects,
methods, Kotlin top-level functions, fields and Kotlin properties (including
`val`/`var` primary-constructor parameters).

Some code is never reported. Its references are attributed to the enclosing
declaration instead:

- Constructors, initialisers and field initialisers count as the class,
  because they run when the class is used.
- Enum constants count as the enum.
- Local and anonymous classes, lambdas and Kotlin object expressions count as
  the enclosing method.
- Kotlin companion objects are transparent: their members belong to the
  enclosing class.

### 3. Roots

| Source | Roots |
|--------|-------|
| Entry points | Java `main(String[])`; Kotlin top-level `main` and `@JvmStatic main` |
| Spring | Classes with `@Component`, `@Service`, `@Repository`, `@Controller`, `@RestController`, `@Configuration`, `@ControllerAdvice`, `@ConfigurationProperties`, `@SpringBootApplication`, `@AutoConfiguration`, `@Aspect`, actuator endpoints, `@FeignClient`, `@HttpExchange`, ...<br>Interfaces extending a Spring Data repository (`JpaRepository`, `CrudRepository`, `MongoRepository`, ...).<br>Methods with `@Bean`, `@*Mapping`, `@EventListener`, `@TransactionalEventListener`, `@Scheduled`, `@KafkaListener`, `@RabbitListener`, `@JmsListener`, `@SqsListener`, `@ExceptionHandler`, `@ModelAttribute`, `@InitBinder`, GraphQL `@QueryMapping`/`@SchemaMapping`, AOP advice, `@Autowired`/`@Inject` setters, ... |
| Jakarta / CDI / JAX-RS / EJB / Micronaut / Quarkus | `@Named`, `@Singleton`, `@ApplicationScoped`, `@Path`, `@GET`/`@POST`/..., `@Produces`, `@Observes` parameters, `@WebServlet`, `@Stateless`, `@Incoming`, ... |
| JPA | `@Converter` classes |
| Testing (with `-test`) | `@Test`, `@ParameterizedTest`, `@BeforeEach`/`@AfterAll`/..., TestNG, `@Nested`, `@MockBean`/`@MockitoBean`, `@Mock`, `@Container`, Cucumber steps, JMH `@Benchmark`, and test classes named `*Test`, `*Tests`, `*IT`, `*Spec` |
| Gradle | `@TaskAction`, `@Input*`, `@Output*`, `@Classpath`, `@Nested`, ... |
| Other | Dagger/Hilt modules, `@AutoService`, Android `@Keep`, picocli `@Command`/`@Option`, Guava `@Subscribe` |
| Strings | String literals equal to a class FQN, in code or annotations (`Class.forName("com.x.Foo")`, `@ConditionalOnClass(name = "com.x.Foo")`). Annotation strings that are code count as member uses (see below). |
| Your own | `-keep`, `-keep-annotation`, and `-library` for the public API |

**Annotation strings** are code only if one of these holds:
- the string is an expression: SpEL `#{…}`, `@bean.method(…)`, a `#variable`,
  `T(…)`, or a `Class#member` reference;
- it is assigned to an attribute that names members in any framework:
  `mappedBy`, `initMethod`, `destroyMethod`, `factoryMethod`, `recover`,
  `fallbackMethod`, `dataProvider`, `dependsOnMethods`, `exclude`, `of`,
  `condition` or `unless`;
- it is in an annotation whose strings all name members: `@MethodSource`,
  `@FieldSource`, `@EnabledIf`, `@DisabledIf`, `@OrderBy`,
  `@AttributeOverride`, `@JsonPropertyOrder`, ...

Identifiers in such strings count as member uses, except SpEL variables
(`#id`), which name parameters. Every other string is ignored: request paths,
`${…}` placeholders, profile and bean names, messages, column names and test
data. The exception is a string in an annotation the rules don't recognise,
which could be a callback name. Its words don't keep anything alive, but a
dead member with that name is reported at medium confidence.

Annotations are matched by simple name. **Custom annotations** declared in
the repository inherit the meaning of the annotations they are annotated
with, so `@Service @interface UseCase` makes every `@UseCase` class a root,
as Spring does.

### 4. Propagation

Starting from the roots, everything a live declaration uses becomes live:

- **Types** are resolved through imports: the same file, the same package,
  an explicit or wildcard import, a Kotlin import alias, or a fully-qualified
  name. Nested types are matched by name.
- **Member imports**: a Java `import static a.B.m` or `import static a.B.*`,
  or a Kotlin import of an object or companion member
  (`import a.Registry.register`, `import a.Foo.Companion.make`). When the
  imported name is used, the owning type becomes live, because the code never
  names the type itself.
- **Methods, fields and properties** are matched by name. A member becomes
  live when its name is used by live code **and** its owning type is live. A
  live member also makes its owner live. Private members only match uses in
  the same file.
- **Overloads are matched by argument count.** A call `log(msg, 1)` reaches
  only the `log` methods that accept two arguments. Java varargs accept their
  fixed parameters or more, and Kotlin parameters with defaults may be
  omitted. A trailing Kotlin lambda counts as an argument. Uses that are not
  calls (method references such as `this::log`, string references, Kotlin
  property syntax for a getter) match every overload. If the grammar can't
  parse a parameter list (for example `String @Nullable ... args`), the
  method accepts any number of arguments.
- **Dispatch (RTA).** A live method makes the matching overrides (same name
  and parameter count) in live subtypes live. This covers calls through an
  interface, and entry points declared on an interface, as in API-first
  controllers that implement an OpenAPI-generated `@GetMapping` interface.
- **Live as soon as their class is:**
  - `Object` methods matched by signature (`toString()`, `equals(Object)`,
    `hashCode()`, `clone()`, `finalize()`), with or without `@Override`;
  - overrides of library methods marked `@Override` or `override`
    (`Runnable.run`, `Comparator.compare`, ...);
  - Java overrides of library methods *without* `@Override`, when another
    class in the repository overrides the same method of the same library
    type with the annotation. For example, one `@Override public void run()`
    in a `Runnable` shows that every `public void run()` in a `Runnable` is an
    override;
  - Kotlin `operator` functions (`invoke`, `getValue`, `componentN`, ...);
  - `java.io` serialisation hooks (`serialVersionUID`, `readObject`, ...);
  - every field and bean accessor of `@Entity`, `@Embeddable`,
    `@MappedSuperclass`, `@Document`, `@Table` and `@ConfigurationProperties`
    types;
  - members with `@Id`, `@Version`, JPA lifecycle callbacks,
    `@PostConstruct`, `@PreDestroy`, `@JsonCreator`, `@JsonProperty`,
    `@JsonValue`, Gson `@SerializedName`, kotlinx `@SerialName` or Lombok
    `@Delegate`.

**Lombok** is modelled by name: a use of `getX`, `setX`, `isX` or `withX`
keeps field `x` alive. That covers `@Getter`, `@Setter`, `@Data`, `@Value`
and `@With`, and also hand-written accessors and Kotlin properties called
from Java. `@Builder` setters share the field's name. `@Singular` adders
(`item` for `items`) and `clearItems` are handled. `@Slf4j`'s `log` needs no
declaration.

**Kotlin ↔ Java.** A Java call to `getTimeout()` keeps the Kotlin property
`timeout` alive. A Kotlin `bean.name` keeps the Java `getName()` alive. This
mapping only applies to uses in Kotlin files.

### 5. Confidence

Reflection makes certainty impossible, so each finding is graded:

| Confidence | When |
|------------|------|
| `high` | No known mechanism uses it. |
| `medium` | It has an annotation that is neither recognised nor declared in the repository. Or it is a public bean accessor (getter/setter), or the field behind one. Or it is a Java method without `@Override` in a class with a library supertype, and nothing in the repository shows it overrides one, so it may implement a library method. Marker interfaces such as `Serializable` and `Cloneable` have no methods, so they don't count. Or it is marked `@SuppressWarnings("unused")`. Or its name appears in a string of an unrecognised annotation. |
| `low` | It is a field, property or accessor of a data-like type: Lombok `@Data`/`@Value`/`@Builder`/..., Kotlin `data class`, record, Jackson/JAXB-annotated, or a name ending in `Dto`, `Request`, `Response`, `Payload`, `Json`, `Body` or `Form`. Serialisation may use it. |

Uncertainty propagates. Code reachable only from a medium (or low) finding is
reported at that confidence, with a note naming the finding it depends on.

Findings are labelled `injected by @Autowired but never used` or `injected via
constructor but never used`. The second covers final fields of a Spring bean
with `@RequiredArgsConstructor`/`@AllArgsConstructor`, and Kotlin constructor
properties of a bean.

## Accuracy

The analysis tries to avoid **false positives**: anything uncertain is
downgraded rather than reported at `high`.

The price is **false negatives**. Members are matched by name, so a dead
`Foo.create()` stays alive if any other live class has a `create()` that is
called. Overloads are told apart only by argument count, not by types. The
same goes for modules that do not depend on each other.

Measured on [spring-framework](https://github.com/spring-projects/spring-framework)
(9.7k files, 1.5M lines, `-library`):

| | |
|---|---|
| High-confidence findings in shipped modules | 21 (1 class, 19 methods, 1 field). About 10 were checked by hand and all were real, as were the 5 overloads that argument-count matching added. |
| Live methods | 41,936 |
| ...kept alive only by a name reference | 8,918 |
| ...whose name is shared with unrelated live methods | 5,336 (60%). This is an upper bound on misses from name matching. |

The true miss rate has not been measured. Measuring it needs a type-aware
oracle, such as deleting sampled declarations and recompiling, or IntelliJ's
"Unused declaration" inspection.

## Performance

Parsing runs in parallel; analysis runs on a single thread. On spring-framework
with 32 cores: 1.3 s and 280 MB of memory for production code, 1.8 s and 540
MB with `-test`. Both scale roughly linearly with code size.

## Limitations

- Name- and arity-based member resolution (see [Accuracy](#accuracy)).
  Planned improvement: use the receiver type where it is visible.
- No module graph: the tree below `dir` is one program.
- Only Java, Kotlin and (approximately) AspectJ are parsed. Groovy, Scala and
  other JVM sources are only scanned for fully-qualified names, so methods
  called only from them are reported.
- Generated sources are only seen if the build has produced them.
- Reflection that no rule covers needs `-keep` or `-keep-annotation`. Unknown
  annotations make findings medium, so they are hidden by default.
- Constructors and enum constants are never reported.
- `-library` cannot detect dead public API.

## Extending

Framework knowledge lives in [`internal/rules/rules.go`](internal/rules/rules.go)
as annotation sets:

| Set | Meaning |
|-----|---------|
| `RootTypes` | Types instantiated or registered by a framework. |
| `RootMembers` | Members invoked or injected by a framework. |
| `OwnerMembers` | Members used by a framework once their class is live. |
| `RootParams` | Parameter annotations that make a method an entry point. |
| `BoundTypes` | Types whose fields and accessors are bound reflectively. |
| `DataTypes` | Types whose members may be serialised; findings in them are low confidence. |
| `Inject` | Injection annotations, used to explain findings. |
| `Neutral` | Known annotations with no effect. Any other unknown annotation lowers confidence. |
| `CodeAttributes`, `CodeAnnotations` | Annotation attributes, and whole annotations, whose strings name members (see [Roots](#3-roots)). |

The file also lists the supertypes that make a Spring Data repository, the
`Object` methods, the serialisation hooks and the Kotlin operator names.
Adding a framework usually means adding a few names to these sets.

## Development

```
go test ./...
```

| Path | Contents |
|------|----------|
| `cmd/deadcode` | CLI flags and output selection |
| `internal/parse` | Discovery, and the tree-sitter walkers that produce declarations and references (`java.go`, `kotlin.go`) |
| `internal/model` | Language-neutral declarations, files and imports |
| `internal/rules` | Framework knowledge |
| `internal/analysis` | Roots, propagation, dispatch and confidence |
| `internal/report` | Text, JSON, template and `-whylive` output |
| `testdata` | Fixture projects |

Fixture projects mark each expected finding with a trailing comment on the
declaration's line: `// dead` (high), `// dead:medium` or `// dead:low`. Add
`!test` (e.g. `// dead !test`) if the finding should disappear with `-test`.
The test runs every fixture with and without `-test` and requires the
reported set to match the markers exactly.
