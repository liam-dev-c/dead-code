package com.example.dto;

import lombok.Builder;
import lombok.Value;

@Value
@Builder
public class UserDto {
    long id;
    String email;
    String unusedField; // dead:low

    @Override
    public String toString() {
        return "UserDto(" + id + ")";
    }
}
