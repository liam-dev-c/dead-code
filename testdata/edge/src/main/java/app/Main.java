package app;

import a.Util;

public class Main {
    public static void main(String[] args) {
        Util.help();
        Runnable r = new Task();
        r.run();
        Shape s = new Square();
        s.area();
        k.ShapesKt.render(new Square());
        x.y.Unrelated.call(Recursive.class);
        new Q();
        new Thread(new QuietTask()).start();
        System.out.println(new Plain());
        java.util.List.of("b", "a").sort(new Cmp());
    }
}

class Task implements Runnable {
    @Override
    public void run() {}
}

interface Shape {
    double area();

    double perimeter(); // dead
}

class Square implements Shape {
    @Override
    public double area() { return 1; }

    @Override
    public double perimeter() { return 4; } // dead
}

class Recursive {
    void loop() { loop(); } // dead
}

class Q implements java.util.function.Supplier<String> {
    @Override
    public String get() { return ""; }
}

// No @Override, but Task overrides Runnable.run with one, so this does too.
class QuietTask implements Runnable {
    public void run() {}
}

// Object methods are dispatched implicitly, annotated or not.
class Plain {
    public String toString() { return ""; }

    public int hashCode() { return 0; }

    public boolean equals(Object o) { return o == this; }

    public String toString(int indent) { return ""; } // dead
}

// Nothing in the repository annotates a Comparator method, so this may or may
// not be an override.
class Cmp implements java.util.Comparator<String> {
    public int compare(String a, String b) { return 0; } // dead:medium
}
