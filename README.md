# deadcode

Finds unreachable classes, methods, fields and properties in Java and Kotlin
repositories, with built-in knowledge of Spring, Lombok, JPA, Jackson, JUnit,
JAX-RS/CDI and Kotlin conventions.

Modelled on Go's [`deadcode`](https://go.dev/blog/deadcode): rather than asking
"is this name used anywhere?", it computes what is **reachable from the
program's roots**. Code that is only used by other dead code is reported too.

```
go install github.com/liam-dev-c/dead-code/cmd/deadcode@latest
deadcode path/to/repo
```

```
src/main/java/com/example/service/UserService.java:21:19: unreachable field: UserService.clock (injected by @Autowired but never used)
src/main/java/com/example/service/UserService.java:28:17: unreachable method: UserService.unusedPublic
src/main/java/com/example/service/LegacyFormatter.java:3:7: unreachable class: LegacyFormatter
src/main/kotlin/com/example/kt/Greeting.kt:28:9: unreachable method: Registry.unused
```

## How it works

1. **Parse** every `.java` / `.kt` file with tree-sitter (in parallel; no build
   or classpath needed). Sources under `build/generated` and
   `target/generated-sources` are read too, since generated code such as
   MapStruct mappers calls user code.
2. **Roots**:
   - `main` methods and Kotlin top-level `main`.
   - Framework entry points: Spring stereotypes (`@Component`, `@Service`,
     `@RestController`, `@Configuration`, …), `@Bean` methods, request
     mappings, `@EventListener`, `@Scheduled`, Kafka/Rabbit/JMS listeners,
     aspects, actuator endpoints, Spring Data repository interfaces, JAX-RS
     resources, CDI beans, and JUnit/TestNG tests (with `-test`).
   - Custom annotations meta-annotated with any of the above, e.g.
     `@Service @interface UseCase`.
   - Class names mentioned in resources: Spring XML, `spring.factories`,
     `AutoConfiguration.imports`, `META-INF/services`, YAML, properties.
   - Class names in string literals (`Class.forName("…")`) and member names in
     annotation strings (`@MethodSource("args")`, SpEL).
3. **Propagate** through references, RTA-style. A type is reached through an
   import-aware name lookup. A method or field is reached when its name (or a
   Lombok/Kotlin accessor name) is used by live code **and** its owning type is
   live. Some members are live as soon as their owner is: overrides of library
   methods (`Runnable.run`, `toString`), Kotlin `operator` functions,
   serialisation hooks, fields of `@Entity` and `@ConfigurationProperties`
   types, `@Id`, `@PostConstruct`, `@JsonCreator`, and Lombok `@Delegate`.

### Lombok

`@Getter`/`@Setter`/`@Data`/`@Value` accessors, `@Builder` setters,
`@Singular` adders and `@With` withers are mapped back to their fields: a call
to `getEmail()`, `.email(...)` or `withEmail(...)` keeps `email` alive. Final
fields of a Spring bean with `@RequiredArgsConstructor` that are never read are
reported as *injected via constructor but never used*.

### Kotlin ↔ Java

A Java call to `getTimeout()` keeps the Kotlin property `timeout` alive.
Kotlin's `bean.name` keeps the Java `getName()` alive. Companion members, top-level
functions (including `FileKt.fn` references from config files) and import
aliases are handled.

## Confidence

Reflection makes complete certainty impossible, so every finding has a
confidence level:

| level  | meaning |
|--------|---------|
| high   | no known mechanism uses it |
| medium | it has an annotation the tool doesn't recognise, or is a public bean accessor (or the field behind one) |
| low    | it is a member of a data-like type (`@Data`, `data class`, record, `*Dto`, Jackson-annotated) and may be serialised |

By default only **high** findings are shown. Use `-confidence=medium` or
`-confidence=low` to see more.

## Flags

| flag | |
|------|--|
| `-test` | include test sources: tests become roots, and dead test code is reported. Without it, code used *only* by tests is reported as dead. |
| `-filter re` | report only declarations whose fully-qualified name matches |
| `-whylive name` | print the path from a root to a declaration (`com.x.Foo.bar`, `Foo.bar` or `bar`) |
| `-json` | JSON output, grouped by package |
| `-f template` | Go `text/template` applied to each package record (fields as in `-json`) |
| `-generated` | also report dead code in generated files |
| `-library` | treat the public API as roots |
| `-keep-annotation A,B` | extra annotations that make a declaration a root |
| `-keep re` | fully-qualified names to treat as roots |
| `-confidence level` | minimum confidence to report (`high`, `medium`, `low`) |
| `-fail` | exit 1 if anything is reported (for CI) |

```
$ deadcode -whylive UserDto.email .
root     method com.example.web.UserController.get  …/UserController.java:17  [@GetMapping]
 ref --> method com.example.service.UserService.find  …/UserService.java:23
 ref --> method com.example.mapper.UserMapper.toDto  …/UserMapper.java:7
 ref --> field com.example.dto.UserDto.email  …/UserDto.java:10
```

## Limitations

The analysis is designed to over-approximate liveness: a reported
declaration should be safe to remove. Methods and fields are resolved by
name, not by type, so a dead method that shares a name with a live one (an
overload, or `process` on two unrelated classes whose owners are both live) is
kept alive. Constructors and enum constants are not reported. Reflection that
no rule describes needs `-keep` or `-keep-annotation`.

## Development

```
go test ./...
```

Fixtures under `testdata/` mark each expected finding with a trailing
`// dead[:confidence]` comment. Add `!test` to a marker when the finding
should disappear under `-test`.
