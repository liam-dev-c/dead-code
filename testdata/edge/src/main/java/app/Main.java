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
