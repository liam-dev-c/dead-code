// Package rules encodes framework knowledge: which annotations, supertypes
// and naming conventions make code reachable without an explicit call.
//
// Annotations are matched by simple name (GetMapping, not
// org.springframework.web.bind.annotation.GetMapping); custom annotations
// declared in the analysed repository that are meta-annotated with a known
// annotation inherit its meaning (Spring's stereotype model).
package rules

import (
	"regexp"
	"strings"
)

type Set map[string]bool

func set(names ...string) Set {
	s := Set{}
	for _, n := range names {
		s[n] = true
	}
	return s
}

func (s Set) Add(names ...string) {
	for _, n := range names {
		s[n] = true
	}
}

// Rules is the knowledge base used by the analysis. Fields are exported so
// that callers can extend them (see -keep-annotation).
type Rules struct {
	// RootTypes: the type is instantiated or registered by a framework.
	RootTypes Set
	// RootMembers: the method/field is invoked or injected by a framework.
	RootMembers Set
	// OwnerMembers: the member is used by a framework, but only once its
	// owning type is live (JPA ids and callbacks, Jackson properties).
	OwnerMembers Set
	// RootParams: an annotation on any parameter makes the method an entry point.
	RootParams Set
	// BoundTypes: every field/property (and bean accessor) is read or written
	// reflectively once the type is live (JPA entities, @ConfigurationProperties).
	BoundTypes Set
	// Injection annotations: not roots, but used to explain findings.
	Inject Set
	// DataTypes: members may be accessed reflectively (serialisation,
	// templating); unused members are reported with low confidence.
	DataTypes Set
	// Neutral annotations never affect reachability or confidence. Any other
	// annotation from outside the repository lowers confidence to medium,
	// because an unknown framework may use the declaration.
	Neutral         Set
	NeutralPrefixes []string
	// RepositorySupertypes: interfaces implemented at runtime by Spring Data.
	RepositorySupertypes Set
	// CodeAttributes are annotation attributes whose strings name members in
	// any framework: mappedBy = "owner", initMethod = "init", ...
	CodeAttributes Set
	// CodeAnnotations are annotations whose strings all name members:
	// @MethodSource("args"), @OrderBy("name"), @JsonPropertyOrder({"a", "b"}).
	CodeAnnotations Set
	// MarkerInterfaces declare no methods, so implementing one cannot make a
	// method an override.
	MarkerInterfaces Set
	// ObjectMethods are java.lang.Object's overridable methods with their
	// parameter counts. They are dispatched dynamically whether or not the
	// override is annotated (string concatenation, collections, logging).
	ObjectMethods map[string]int
	// Serialization members are invoked by java.io serialisation.
	Serialization Set
	// KotlinOperators: `operator fun` with these names are invoked implicitly
	// (delegation, destructuring, iteration, invocation).
	KotlinOperators Set
}

func Default() *Rules {
	return &Rules{
		RootTypes: set(
			// Spring stereotypes and configuration
			"SpringBootApplication", "Configuration", "Component", "Service", "Repository",
			"Controller", "RestController", "ControllerAdvice", "RestControllerAdvice",
			"ConfigurationProperties", "AutoConfiguration", "EnableAutoConfiguration",
			"Aspect", "TestConfiguration", "Endpoint", "WebEndpoint", "JmxEndpoint",
			"RestControllerEndpoint", "ControllerEndpoint", "ServletEndpoint", "EndpointExtension",
			"EndpointWebExtension", "FeignClient", "HttpExchange", "JsonComponent",
			"EnableWebSecurity", "EnableMethodSecurity", "GrpcService", "GrpcAdvice",
			"SpringBootTest", "WebMvcTest", "WebFluxTest", "DataJpaTest", "DataMongoTest",
			"JdbcTest", "JsonTest", "RestClientTest", "DataR2dbcTest", "GraphQlTest",
			"SpringBootConfiguration", "ImportAutoConfiguration",
			// Jakarta / CDI / JAX-RS / Micronaut / Quarkus
			"Named", "Singleton", "ApplicationScoped", "RequestScoped", "SessionScoped",
			"Dependent", "Path", "Provider", "ApplicationPath", "Interceptor", "Decorator",
			"Alternative", "Startup", "QuarkusTest", "MicronautTest",
			"WebServlet", "WebFilter", "WebListener", "ServerEndpoint", "Stateless", "Stateful",
			"MessageDriven", "Factory", "Bean",
			// JPA: attribute converters are discovered by the provider. Entities
			// themselves are only live when referenced (see BoundTypes).
			"Converter", "StaticMetamodel",
			// Testing
			"Nested", "Suite", "RunWith", "Testcontainers", "CucumberContextConfiguration",
			// DI frameworks, service loaders, Android
			"Module", "Subcomponent", "AutoService", "HiltAndroidApp", "AndroidEntryPoint",
			"HiltViewModel", "Keep",
		),
		OwnerMembers: set(
			// JPA identity and lifecycle callbacks
			"Id", "EmbeddedId", "Version", "PrePersist", "PostPersist", "PreUpdate",
			"PostUpdate", "PreRemove", "PostRemove", "PostLoad",
			// Bean lifecycle: invoked once the bean exists
			"PostConstruct", "PreDestroy",
			// Jackson / Gson / kotlinx / JAXB
			"JsonCreator", "JsonValue", "JsonProperty", "JsonAnySetter", "JsonAnyGetter",
			"JsonGetter", "JsonSetter", "JsonKey", "JsonUnwrapped", "JsonRawValue",
			"JsonIdentityReference", "JsonManagedReference", "JsonBackReference",
			"SerializedName", "Expose", "Json", "JsonNames", "SerialName", "XmlElement",
			"XmlAttribute", "XmlValue", "XmlElementWrapper",
			// Lombok: the delegate's methods are generated on the owner
			"Delegate",
		),
		RootMembers: set(
			// Spring
			"Bean", "RequestMapping", "GetMapping", "PostMapping", "PutMapping", "DeleteMapping",
			"PatchMapping", "MessageMapping", "SubscribeMapping", "MessageExceptionHandler",
			"SchemaMapping", "QueryMapping", "MutationMapping", "SubscriptionMapping",
			"BatchMapping", "GraphQlExceptionHandler", "EventListener", "TransactionalEventListener",
			"ApplicationModuleListener", "Scheduled", "Schedules", "SchedulerLock",
			"KafkaListener", "KafkaHandler", "RabbitListener", "RabbitHandler", "JmsListener",
			"SqsListener", "SnsListener", "StreamListener", "ServiceActivator", "Transformer",
			"Splitter", "Aggregator", "Router", "Filter", "InboundChannelAdapter",
			"ExceptionHandler", "ModelAttribute", "InitBinder", "ResponseBody",
			"Autowired", "Inject", "Lookup",
			"Around", "Before", "After", "AfterReturning", "AfterThrowing", "Pointcut",
			"DeclareParents", "ReadOperation", "WriteOperation", "DeleteOperation",
			"Recover", "HttpExchange", "GetExchange", "PostExchange", "PutExchange",
			"DeleteExchange", "PatchExchange", "Value", "Resource", "PersistenceContext",
			"PersistenceUnit", "ManagedOperation", "ManagedAttribute", "DynamicPropertySource",
			// JAX-RS / CDI / EJB / Micronaut
			"GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS", "Path", "Produces",
			"Disposes", "AroundInvoke", "AroundConstruct", "Schedule", "Timeout", "Get",
			"Post", "Put", "Delete", "Patch", "Incoming", "Outgoing", "Channel", "Route",
			"ConsumeEvent", "Startup", "Provides", "Binds", "BindsInstance", "IntoSet", "IntoMap",
			// JUnit 4/5, TestNG, Kotest, Cucumber, JMH, testing support
			"Test", "ParameterizedTest", "RepeatedTest", "TestFactory", "TestTemplate",
			"BeforeEach", "AfterEach", "BeforeAll", "AfterAll", "BeforeClass", "AfterClass",
			"BeforeMethod", "AfterMethod", "BeforeSuite", "AfterSuite", "BeforeTest",
			"AfterTest", "BeforeGroups", "AfterGroups", "DataProvider", "Factory", "Rule",
			"ClassRule", "RegisterExtension", "TempDir", "Parameters", "Parameter", "Theory",
			"DataPoint", "DataPoints", "MockBean", "MockitoBean", "SpyBean", "MockitoSpyBean",
			"Mock", "Spy", "InjectMocks", "Captor", "LocalServerPort", "LocalManagementPort",
			"Container", "ServiceConnection", "Given", "When", "Then", "And", "But",
			"Benchmark", "Setup", "TearDown", "ParameterType", "DataTableType",
			"ArchTest", "Property", "Provide", "Example",
			// Gradle task and extension properties (buildSrc, plugins)
			"TaskAction", "Input", "InputFile", "InputFiles", "InputDirectory", "OutputFile",
			"OutputFiles", "OutputDirectory", "OutputDirectories", "Classpath",
			"CompileClasspath", "Nested", "Console", "LocalState", "Destroys", "OptionValues",
			// Android, event buses, picocli & misc
			"OnLifecycleEvent", "Subscribe", "JavascriptInterface", "OnEvent", "Keep",
			"UsedByReflection", "VisibleForReflection", "Command", "Option", "Parameters",
			"Mixin", "Spec", "ParentCommand",
		),
		RootParams: set("Observes", "ObservesAsync", "Disposes"),
		BoundTypes: set(
			"Entity", "Embeddable", "MappedSuperclass", "Document", "Node",
			"RelationshipProperties", "RedisHash", "Table", "ConfigurationProperties",
			"ConstructorBinding", "Table",
		),
		Inject: set("Autowired", "Inject", "Value", "Resource", "PersistenceContext"),
		DataTypes: set(
			// Lombok
			"Data", "Value", "Getter", "Setter", "Builder", "SuperBuilder", "AllArgsConstructor",
			"NoArgsConstructor", "Jacksonized", "With", "ToString", "EqualsAndHashCode",
			// Jackson / serialisation
			"JsonInclude", "JsonIgnoreProperties", "JsonTypeInfo", "JsonSubTypes",
			"JsonTypeName", "JsonNaming", "JsonPropertyOrder", "JsonAutoDetect",
			"JsonRootName", "JsonFormat", "Serializable", "XmlRootElement", "XmlType",
			"XmlAccessorType", "Schema", "ApiModel", "Immutable", "Introspected",
		),
		Neutral: set(
			"Override", "Deprecated", "SuppressWarnings", "Suppress", "FunctionalInterface",
			"SafeVarargs", "Nullable", "NonNull", "NotNull", "Nonnull", "CheckForNull",
			"NullMarked", "NullUnmarked", "CheckReturnValue", "CanIgnoreReturnValue",
			"MustBeClosed", "ThreadSafe", "NotThreadSafe", "GuardedBy", "Immutable",
			"VisibleForTesting", "Beta", "OverridingMethodsMustInvokeSuper", "Contract",
			"Documented", "Retention", "Target", "Inherited", "Repeatable", "MustBeDocumented",
			"JvmField", "JvmOverloads", "JvmSuppressWildcards", "JvmWildcard", "JvmInline",
			"JvmDefault", "JvmRecord", "Throws", "Volatile", "Synchronized", "Transient",
			"Strictfp", "OptIn", "RequiresOptIn", "ExperimentalStdlibApi", "PublishedApi",
			"DslMarker", "BuilderInference", "OverloadResolutionByLambdaReturnType",
			"Generated", "Language", "Subst", "Pattern", "RegExp", "TestOnly", "ApiStatus.Internal",
			"Internal", "Experimental", "UnstableApi", "DelicateCoroutinesApi", "Serial",
			// Lombok (accessor generation is modelled separately)
			"Data", "Value", "Getter", "Setter", "Builder", "SuperBuilder", "ToString",
			"EqualsAndHashCode", "NoArgsConstructor", "AllArgsConstructor",
			"RequiredArgsConstructor", "Slf4j", "Log", "Log4j", "Log4j2", "CommonsLog",
			"XSlf4j", "JBossLog", "Flogger", "CustomLog", "Singular", "With", "Wither",
			"NonFinal", "SneakyThrows", "UtilityClass", "Cleanup", "Accessors",
			"FieldDefaults", "FieldNameConstants", "Default", "ObtainVia", "Locked",
			"Jacksonized", "StandardException", "Tolerate", "Helper", "ExtensionMethod",
			"Synchronized", "Builder.Default",
			// Spring (cross-cutting, do not create entry points)
			"Transactional", "Async", "Cacheable", "CacheEvict", "CachePut", "Caching",
			"CacheConfig", "Retryable", "Backoff", "PreAuthorize", "PostAuthorize",
			"PreFilter", "PostFilter", "Secured", "RolesAllowed", "PermitAll", "DenyAll",
			"Lazy", "Primary", "Qualifier", "Order", "Priority", "Profile", "Scope",
			"DependsOn", "Conditional", "Validated", "Valid", "ResponseStatus", "RequestBody",
			"PathVariable", "RequestParam", "RequestHeader", "CookieValue", "RequestPart",
			"RequestAttribute", "SessionAttribute", "SessionAttributes", "MatrixVariable",
			"CrossOrigin", "Import", "ImportResource", "ComponentScan", "ComponentScans",
			"PropertySource", "PropertySources", "EnableScheduling", "EnableAsync",
			"EnableCaching", "EnableTransactionManagement", "EnableJpaRepositories",
			"EnableConfigurationProperties", "ConfigurationPropertiesScan", "EnableRetry",
			"EnableFeignClients", "EnableKafka", "EnableRabbit", "EnableJms",
			"EnableAspectJAutoProxy", "EnableWebMvc", "EnableWebFlux", "EntityScan",
			"EnableMongoRepositories", "EnableR2dbcRepositories", "EnableBatchProcessing",
			"EnableIntegration", "EnableDiscoveryClient", "EnableJpaAuditing",
			"Payload", "Header", "Headers", "DestinationVariable", "SendTo", "SendToUser",
			"Argument", "ContextValue", "LocalContextValue", "AuthenticationPrincipal",
			"CurrentSecurityContext", "DefaultValue", "Name", "DurationUnit", "DataSizeUnit",
			"NestedConfigurationProperty", "DeprecatedConfigurationProperty",
			"NumberFormat", "DateTimeFormat", "ActiveProfiles", "TestPropertySource",
			"DirtiesContext", "Sql", "SqlGroup", "AutoConfigureMockMvc", "AutoConfigureWebTestClient",
			"AutoConfigureTestDatabase", "Commit", "Rollback", "WithMockUser", "WithUserDetails",
			"ContextConfiguration", "SpringJUnitConfig", "Import", "Timed", "Counted", "Observed",
			"Param", "Lock", "QueryHints", "EntityGraph", "Procedure", "Async",
			// JPA/validation/Jackson field-level metadata
			"Column", "GeneratedValue", "SequenceGenerator", "TableGenerator", "OneToMany",
			"ManyToOne", "OneToOne", "ManyToMany", "JoinColumn", "JoinColumns", "JoinTable",
			"Enumerated", "Temporal", "Lob", "Embedded", "ElementCollection",
			"CollectionTable", "OrderBy", "OrderColumn", "MapKey", "Basic", "Convert",
			"AttributeOverride", "AttributeOverrides", "Inheritance", "DiscriminatorColumn",
			"DiscriminatorValue", "NamedQuery", "NamedQueries", "Index", "UniqueConstraint",
			"CreatedDate", "LastModifiedDate", "CreatedBy", "LastModifiedBy", "CreationTimestamp",
			"UpdateTimestamp", "Formula", "Where", "SQLDelete", "SQLRestriction", "BatchSize",
			"Fetch", "Cascade", "NaturalId", "Type", "JdbcTypeCode", "DynamicUpdate",
			"DynamicInsert", "EntityListeners", "Field", "Indexed", "DBRef", "MongoId",
			"Size", "Min", "Max", "NotBlank", "NotEmpty", "Email", "Positive", "PositiveOrZero",
			"Negative", "NegativeOrZero", "Past", "PastOrPresent", "Future", "FutureOrPresent",
			"DecimalMin", "DecimalMax", "Digits", "AssertTrue", "AssertFalse", "Null",
			"URL", "Length", "Range", "UUID",
			"JsonIgnore", "JsonInclude", "JsonFormat", "JsonIgnoreProperties", "JsonNaming",
			"JsonPropertyOrder", "JsonAlias", "JsonView", "JsonTypeInfo", "JsonSubTypes",
			"JsonTypeName", "JsonPropertyDescription", "JsonClassDescription", "JsonMerge",
			"JsonSerialize", "JsonDeserialize", "JsonAutoDetect", "JsonRootName", "Transient",
			"Schema", "Operation", "ApiResponse", "ApiResponses", "Parameter", "Tag",
			"ApiModelProperty", "ApiOperation", "Hidden", "ArraySchema", "Content",
			// Testing metadata
			"DisplayName", "DisplayNameGeneration", "Tag", "Tags", "Disabled", "Ignore",
			"Timeout", "Order", "TestMethodOrder", "TestInstance", "ValueSource",
			"CsvSource", "CsvFileSource", "EnumSource", "MethodSource", "ArgumentsSource",
			"NullSource", "EmptySource", "NullAndEmptySource", "FieldSource",
			"EnabledOnOs", "DisabledOnOs", "EnabledIf", "DisabledIf", "EnabledIfEnvironmentVariable",
			"DisabledIfEnvironmentVariable", "EnabledIfSystemProperty", "DisabledIfSystemProperty",
			"Execution", "ResourceLock", "Isolated", "MockitoSettings", "Sql", "Category",
			"FixMethodOrder", "WireMockTest", "AutoClose",
			// Gradle metadata
			"PathSensitive", "IgnoreEmptyDirectories", "NormalizeLineEndings", "Optional",
			"SkipWhenEmpty", "Incremental", "CacheableTask", "DisableCachingByDefault",
			"UntrackedTask", "CacheableTransform", "ReplacedBy", "ToBeReplacedByLazyProperty",
		),
		NeutralPrefixes: []string{"Conditional", "Enable", "AutoConfigure", "Json", "Disabled", "Enabled"},
		RepositorySupertypes: set(
			"Repository", "CrudRepository", "ListCrudRepository", "PagingAndSortingRepository",
			"ListPagingAndSortingRepository", "JpaRepository", "JpaSpecificationExecutor",
			"QuerydslPredicateExecutor", "QueryByExampleExecutor", "MongoRepository",
			"ReactiveMongoRepository", "ReactiveCrudRepository", "ReactiveSortingRepository",
			"R2dbcRepository", "CoroutineCrudRepository", "CoroutineSortingRepository",
			"ElasticsearchRepository", "Neo4jRepository", "ReactiveNeo4jRepository",
			"CassandraRepository", "KeyValueRepository", "RevisionRepository",
			"JpaRepositoryImplementation", "ListQuerydslPredicateExecutor",
		),
		CodeAttributes: set("mappedBy", "initMethod", "destroyMethod", "factoryMethod",
			"recover", "fallbackMethod", "dataProvider", "dependsOnMethods", "exclude", "of",
			"onlyExplicitlyIncluded", "condition", "unless"),
		CodeAnnotations: set("MethodSource", "FieldSource", "EnabledIf", "DisabledIf",
			"OrderBy", "AttributeOverride", "AssociationOverride", "MapKey",
			"JsonPropertyOrder", "JsonIgnoreProperties", "JsonIncludeProperties"),
		MarkerInterfaces: set("Serializable", "Cloneable", "RandomAccess", "EventListener",
			"Remote", "Annotation", "Any"),
		ObjectMethods: map[string]int{"toString": 0, "equals": 1, "hashCode": 0, "clone": 0, "finalize": 0},
		Serialization: set("serialVersionUID", "serialPersistentFields", "readObject",
			"writeObject", "readObjectNoData", "readResolve", "writeReplace", "readExternal",
			"writeExternal"),
		KotlinOperators: set(
			"getValue", "setValue", "provideDelegate", "invoke", "iterator", "next", "hasNext",
			"contains", "get", "set", "plus", "minus", "times", "div", "rem", "rangeTo",
			"rangeUntil", "unaryPlus", "unaryMinus", "not", "inc", "dec", "compareTo",
			"plusAssign", "minusAssign", "timesAssign", "divAssign", "remAssign", "equals",
			"component1", "component2", "component3", "component4", "component5",
			"component6", "component7", "component8", "component9", "component10",
		),
	}
}

// spelLike matches strings that are expressions rather than names: SpEL
// templates (#{...}), type references (T(...)), bean references (@bean.x),
// variables (#id), and Class#member references. Paths, ${...} placeholders,
// messages and plain names do not match.
var spelLike = regexp.MustCompile(`#\{|\bT\(|(?:^|[^\w$])[#@][A-Za-z_$]|[\w$]#[A-Za-z_$]`)

// IsCodeString reports whether a string in attribute attr of annotation ann
// may name members.
func (r *Rules) IsCodeString(ann, attr, s string) bool {
	return r.CodeAttributes[attr] || r.CodeAnnotations[ann] || spelLike.MatchString(s)
}

// IsNeutral reports whether an annotation is known not to affect reachability.
func (r *Rules) IsNeutral(name string) bool {
	if r.Neutral[name] {
		return true
	}
	for _, p := range r.NeutralPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// IsKnown reports whether the annotation is understood by the rules at all.
func (r *Rules) IsKnown(name string) bool {
	return r.IsNeutral(name) || r.RootTypes[name] || r.RootMembers[name] || r.OwnerMembers[name] ||
		r.CodeAnnotations[name] ||
		r.RootParams[name] || r.BoundTypes[name] || r.DataTypes[name] || r.Inject[name]
}
