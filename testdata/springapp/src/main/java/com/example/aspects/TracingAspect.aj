package com.example.aspects;

public aspect TracingAspect {
    pointcut traced(): execution(* com.example..*(..));

    before(): traced() {
        Tracer.trace(thisJoinPoint);
    }
}
