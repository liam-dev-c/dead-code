package overloads;

import java.util.function.Function;

public class Overloads {
    public static void main(String[] args) {
        Overloads o = new Overloads();
        o.log("a");
        o.log("a", 1);
        o.format("a", "b", "c");
        o.sum();
        o.annotatedVarargs("a", "b", "c");
        Function<String, String> f = o::convert;
        k.KotlinOverloads.INSTANCE.greet("x");
        k.KotlinOverloadsKt.useOverloads();
    }

    void log(String msg) {}

    void log(String msg, int level) {}

    void log(String msg, int level, Throwable t) {} // dead

    void log() {} // dead

    // Varargs accept any count from the fixed parameters up.
    void format(String pattern, Object... args) {}

    void format() {} // dead

    void sum(int... values) {}

    // Type-use annotations on varargs are not supported by the grammar; the
    // method must still accept the call.
    void annotatedVarargs(Object first, String @Nullable ... rest) {}

    // A method reference has no argument count, so every overload stays.
    String convert(String s) { return s; }

    String convert(String s, int radix) { return s; }
}
